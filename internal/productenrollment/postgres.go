// SPDX-License-Identifier: AGPL-3.0-only

package productenrollment

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Store struct {
	InstallationLimit int
	RegistrationLimit int
	CheckProject      func(context.Context, pgx.Tx, string) error
	Pool              *pgxpool.Pool
	Now               func() time.Time
}
type EnrollmentRequest struct {
	Descriptor string      `json:"descriptor"`
	Grant      SignedGrant `json:"grant"`
	Proof      string      `json:"proof,omitempty"`
}
type Receipt struct {
	Version        int    `json:"version"`
	RequestID      string `json:"request_id"`
	ProjectID      string `json:"project_id"`
	ApplicationID  string `json:"application_id"`
	Package        string `json:"package_name"`
	Certificate    string `json:"signing_cert_sha256"`
	DeviceID       string `json:"device_id"`
	InstallationID string `json:"installation_id"`
	Status         string `json:"status"`
	Generation     string `json:"server_generation"`
}
type Challenge struct {
	RequestID string `json:"request_id"`
	Nonce     string `json:"nonce"`
	ExpiresAt int64  `json:"expires_at"`
}

func (s *Store) now() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}
func (s *Store) begin(ctx context.Context) (pgx.Tx, error) {
	return s.Pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.Serializable})
}
func audit(ctx context.Context, tx pgx.Tx, project, action, subject string) error {
	_, e := tx.Exec(ctx, `INSERT INTO product_audit(project_id,action,subject) VALUES($1,$2,$3)`, project, action, subject)
	return e
}

func (s *Store) authorize(ctx context.Context, tx pgx.Tx, r EnrollmentRequest, checkTime bool) (Descriptor, Grant, string, error) {
	d, raw, e := DecodeDescriptor(r.Descriptor)
	if e != nil {
		return d, Grant{}, "", ErrDenied
	}
	digest := Hash(raw)
	if s.CheckProject != nil {
		if e := s.CheckProject(ctx, tx, d.ProjectID); e != nil {
			return d, Grant{}, digest, e
		}
	}
	var key, pkg, cert, provider, status, issuerStatus string
	e = tx.QueryRow(ctx, `SELECT a.package_name,a.signing_cert_sha256,a.provider_id,a.status,k.public_key,k.status FROM product_applications a JOIN product_grant_issuers k ON k.project_id=a.project_id WHERE a.project_id=$1 AND a.id=$2 FOR SHARE OF a,k`, d.ProjectID, d.ApplicationID).Scan(&pkg, &cert, &provider, &status, &key, &issuerStatus)
	if e != nil || pkg != d.Package || cert != d.Certificate || provider != d.Provider || status != "active" || issuerStatus != "active" {
		return d, Grant{}, digest, ErrDenied
	}
	pub, e := PublicKey(key)
	if e != nil {
		return d, Grant{}, digest, ErrDenied
	}
	g, e := VerifyGrant(r.Grant, pub, d, digest, s.now(), false)
	if e == nil && checkTime && (s.now().Unix() < g.NotBefore || s.now().Unix() >= g.ExpiresAt) {
		e = ErrGrantExpired
	}
	return d, g, digest, e
}

func (s *Store) Challenge(ctx context.Context, r EnrollmentRequest) (Challenge, error) {
	var out Challenge
	tx, e := s.begin(ctx)
	if e != nil {
		return out, e
	}
	defer tx.Rollback(ctx)
	d, g, digest, e := s.authorize(ctx, tx, r, true)
	if e != nil {
		return out, e
	}
	var existingDigest, nonce, status, grantID string
	var expires time.Time
	e = tx.QueryRow(ctx, `SELECT descriptor_digest,nonce,status,grant_id,expires_at FROM product_registration_requests WHERE id=$1 FOR UPDATE`, d.RequestID).Scan(&existingDigest, &nonce, &status, &grantID, &expires)
	if e == nil {
		if existingDigest != digest {
			return out, ErrConflict
		}
		if status == "complete" {
			return out, ErrConflict
		}
		if expires.After(s.now()) && grantID == g.ID {
			return Challenge{d.RequestID, nonce, expires.Unix()}, tx.Commit(ctx)
		}
		if expires.After(s.now()) {
			return out, ErrConflict
		}
	} else if !errors.Is(e, pgx.ErrNoRows) {
		return out, e
	} else if s.RegistrationLimit > 0 {
		var n int
		if e = tx.QueryRow(ctx, `SELECT count(*) FROM product_registration_requests WHERE project_id=$1`, d.ProjectID).Scan(&n); e != nil {
			return out, e
		}
		if n >= s.RegistrationLimit {
			return out, ErrResourceExhausted
		}
	}
	var b [32]byte
	if _, e = rand.Read(b[:]); e != nil {
		return out, e
	}
	nonce = base64.StdEncoding.EncodeToString(b[:])
	expires = s.now().Add(2 * time.Minute)
	if expires.Unix() > g.ExpiresAt {
		expires = time.Unix(g.ExpiresAt, 0)
	}
	_, e = tx.Exec(ctx, `INSERT INTO product_registration_requests(id,project_id,application_id,grant_id,descriptor_digest,descriptor,nonce,expires_at,status) VALUES($1,$2,$3,$4,$5,$6,$7,$8,'pending') ON CONFLICT(id) DO UPDATE SET grant_id=EXCLUDED.grant_id,nonce=EXCLUDED.nonce,expires_at=EXCLUDED.expires_at WHERE product_registration_requests.status='pending' AND product_registration_requests.expires_at <= $9`, d.RequestID, d.ProjectID, d.ApplicationID, g.ID, digest, r.Descriptor, nonce, expires, s.now())
	if e != nil {
		return out, ErrConflict
	}
	if e = audit(ctx, tx, d.ProjectID, "registration.challenge", d.RequestID); e != nil {
		return out, e
	}
	return Challenge{d.RequestID, nonce, expires.Unix()}, tx.Commit(ctx)
}

func (s *Store) Complete(ctx context.Context, r EnrollmentRequest) (Receipt, error) {
	var out Receipt
	tx, e := s.begin(ctx)
	if e != nil {
		return out, e
	}
	defer tx.Rollback(ctx)
	d, g, digest, e := s.authorize(ctx, tx, r, false)
	if e != nil {
		return out, e
	}
	var savedDigest, nonce, status, grantID string
	var proofHash *string
	var response []byte
	var expires time.Time
	e = tx.QueryRow(ctx, `SELECT descriptor_digest,nonce,status,grant_id,expires_at,proof_digest,response FROM product_registration_requests WHERE id=$1 FOR UPDATE`, d.RequestID).Scan(&savedDigest, &nonce, &status, &grantID, &expires, &proofHash, &response)
	if e != nil || savedDigest != digest || grantID != g.ID {
		return out, ErrDenied
	}
	if status == "complete" {
		if proofHash == nil || *proofHash != Hash([]byte(r.Proof)) {
			return out, ErrDenied
		}
		if e = json.Unmarshal(response, &out); e != nil {
			return out, e
		}
		var valid bool
		e = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM devices d JOIN installations i ON i.device_id=d.id JOIN product_service_state s ON s.singleton=true WHERE d.id=$1 AND d.public_key=$2 AND d.status='active' AND i.id=$3 AND i.status='active' AND i.project_id=$4 AND i.application_id=$5 AND s.generation=$6)`, out.DeviceID, d.PublicKey, out.InstallationID, d.ProjectID, d.ApplicationID, out.Generation).Scan(&valid)
		if e != nil {
			return out, e
		}
		if !valid {
			return out, ErrRecoveryRequired
		}
		return out, tx.Commit(ctx)
	}
	if !expires.After(s.now()) || s.now().Unix() < g.NotBefore || s.now().Unix() >= g.ExpiresAt {
		return out, ErrGrantExpired
	}
	pub, e := PublicKey(d.PublicKey)
	if e != nil || !VerifyProof(pub, nonce, r.Proof) {
		return out, ErrDenied
	}
	var generation string
	if e = tx.QueryRow(ctx, `SELECT generation FROM product_service_state WHERE singleton=true`).Scan(&generation); e != nil {
		return out, e
	}
	if d.DeviceID != "" && (d.Generation == "" || d.Generation != generation) {
		return out, ErrRecoveryRequired
	}
	// One key may serve several applications, but can never silently get a replacement ID.
	if _, e = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,17))`, d.PublicKey); e != nil {
		return out, e
	}
	var deviceID, deviceKey, deviceStatus string
	if d.DeviceID != "" {
		e = tx.QueryRow(ctx, `SELECT id,public_key,status FROM devices WHERE id=$1 FOR UPDATE`, d.DeviceID).Scan(&deviceID, &deviceKey, &deviceStatus)
		if errors.Is(e, pgx.ErrNoRows) {
			return out, ErrRecoveryRequired
		}
		if e != nil {
			return out, e
		}
		if deviceKey != d.PublicKey || deviceStatus != "active" {
			return out, ErrDenied
		}
	} else {
		rows, e := tx.Query(ctx, `SELECT id,public_key,status FROM devices WHERE public_key=$1 FOR UPDATE`, d.PublicKey)
		if e != nil {
			return out, e
		}
		n := 0
		for rows.Next() {
			n++
			if e = rows.Scan(&deviceID, &deviceKey, &deviceStatus); e != nil {
				rows.Close()
				return out, e
			}
		}
		e = rows.Err()
		rows.Close()
		if e != nil {
			return out, e
		}
		if n > 1 {
			return out, ErrConflict
		}
		if n == 1 && deviceStatus != "active" {
			return out, ErrDenied
		}
		if n == 0 {
			deviceID = NewID("dev")
			_, e = tx.Exec(ctx, `INSERT INTO devices(id,public_key,status,created_at,updated_at) VALUES($1,$2,'active',$3,$3)`, deviceID, d.PublicKey, s.now())
			if e != nil {
				return out, e
			}
		}
	}
	var installation, installationStatus, boundDevice, boundKey, boundProject, boundApp string
	e = tx.QueryRow(ctx, `SELECT o.installation_id,i.status,COALESCE(i.device_id,''),i.public_key,i.project_id,i.application_id FROM product_installation_owners o JOIN installations i ON i.id=o.installation_id WHERE o.project_id=$1 AND o.application_id=$2 AND o.instance_id=$3 AND o.device_id=$4`, d.ProjectID, d.ApplicationID, d.Instance, deviceID).Scan(&installation, &installationStatus, &boundDevice, &boundKey, &boundProject, &boundApp)
	if e == nil && (boundDevice != deviceID || boundKey != d.PublicKey || boundProject != d.ProjectID || boundApp != d.ApplicationID) {
		return out, ErrRecoveryRequired
	}
	if e == nil && installationStatus != "active" {
		return out, ErrDenied
	}
	if errors.Is(e, pgx.ErrNoRows) {
		if s.InstallationLimit > 0 {
			var count int
			if e = tx.QueryRow(ctx, `SELECT count(*) FROM installations WHERE project_id=$1 AND status='active'`, d.ProjectID).Scan(&count); e != nil {
				return out, e
			}
			if count >= s.InstallationLimit {
				return out, ErrResourceExhausted
			}
		}
		installation = NewID("ins")
		_, e = tx.Exec(ctx, `INSERT INTO installations(id,project_id,application_id,public_key,status,created_at,device_id) VALUES($1,$2,$3,$4,'active',$5,$6)`, installation, d.ProjectID, d.ApplicationID, d.PublicKey, s.now(), deviceID)
		if e != nil {
			return out, e
		}
		_, e = tx.Exec(ctx, `INSERT INTO product_installation_owners(project_id,application_id,instance_id,device_id,installation_id) VALUES($1,$2,$3,$4,$5)`, d.ProjectID, d.ApplicationID, d.Instance, deviceID, installation)
	}
	if e != nil {
		return out, e
	}
	_, e = tx.Exec(ctx, `UPDATE deliveries SET status='failed',last_error='installation superseded',updated_at=now() WHERE installation_id IN (SELECT installation_id FROM product_installation_owners WHERE project_id=$1 AND application_id=$2 AND device_id=$3 AND instance_id<>$4) AND status IN ('queued','sent')`, d.ProjectID, d.ApplicationID, deviceID, d.Instance)
	if e != nil {
		return out, e
	}
	_, e = tx.Exec(ctx, `UPDATE installations SET status='revoked' WHERE id IN (SELECT installation_id FROM product_installation_owners WHERE project_id=$1 AND application_id=$2 AND device_id=$3 AND instance_id<>$4)`, d.ProjectID, d.ApplicationID, deviceID, d.Instance)
	if e != nil {
		return out, e
	}
	out = Receipt{1, d.RequestID, d.ProjectID, d.ApplicationID, d.Package, d.Certificate, deviceID, installation, "registered", generation}
	response, e = json.Marshal(out)
	if e != nil {
		return out, e
	}
	_, e = tx.Exec(ctx, `UPDATE product_registration_requests SET status='complete',proof_digest=$2,response=$3 WHERE id=$1`, d.RequestID, Hash([]byte(r.Proof)), response)
	if e != nil {
		return out, e
	}
	if e = audit(ctx, tx, d.ProjectID, "registration.complete", installation); e != nil {
		return out, e
	}
	return out, tx.Commit(ctx)
}

func (s *Store) CreateProject(ctx context.Context, id, key string) error {
	if !identifier.MatchString(id) {
		return ErrDenied
	}
	if _, e := PublicKey(key); e != nil {
		return e
	}
	tx, e := s.begin(ctx)
	if e != nil {
		return e
	}
	defer tx.Rollback(ctx)
	if _, e = tx.Exec(ctx, `INSERT INTO projects(id) VALUES($1) ON CONFLICT DO NOTHING`, id); e != nil {
		return e
	}
	_, e = tx.Exec(ctx, `INSERT INTO product_grant_issuers(project_id,public_key,status) VALUES($1,$2,'active') ON CONFLICT DO NOTHING`, id, key)
	if e != nil {
		return ErrConflict
	}
	var actual, status string
	if e = tx.QueryRow(ctx, `SELECT public_key,status FROM product_grant_issuers WHERE project_id=$1`, id).Scan(&actual, &status); e != nil {
		return e
	}
	if actual != key || status != "active" {
		return ErrConflict
	}
	if e = audit(ctx, tx, id, "project.create", id); e != nil {
		return e
	}
	return tx.Commit(ctx)
}
func (s *Store) CreateApplication(ctx context.Context, project, id, pkg, cert, provider string) error {
	if !identifier.MatchString(project) || !identifier.MatchString(id) || !packageName.MatchString(pkg) || !fingerprint.MatchString(cert) || !identifier.MatchString(provider) {
		return ErrDenied
	}
	tx, e := s.begin(ctx)
	if e != nil {
		return e
	}
	defer tx.Rollback(ctx)
	_, e = tx.Exec(ctx, `INSERT INTO product_applications(project_id,id,package_name,signing_cert_sha256,provider_id,status) VALUES($1,$2,$3,$4,$5,'active') ON CONFLICT DO NOTHING`, project, id, pkg, cert, provider)
	if e != nil {
		return ErrConflict
	}
	var actualPackage, actualCert, actualProvider, status string
	if e = tx.QueryRow(ctx, `SELECT package_name,signing_cert_sha256,provider_id,status FROM product_applications WHERE project_id=$1 AND id=$2`, project, id).Scan(&actualPackage, &actualCert, &actualProvider, &status); e != nil {
		return e
	}
	if actualPackage != pkg || actualCert != cert || actualProvider != provider || status != "active" {
		return ErrConflict
	}
	if e = audit(ctx, tx, project, "application.create", id); e != nil {
		return e
	}
	return tx.Commit(ctx)
}

// ChangeAuthority revokes one exact principal or rotates an issuer without deleting durable history.
func (s *Store) ChangeAuthority(ctx context.Context, project, kind, id, publicKey string) error {
	if !identifier.MatchString(project) {
		return ErrDenied
	}
	tx, e := s.begin(ctx)
	if e != nil {
		return e
	}
	defer tx.Rollback(ctx)
	var count int64
	switch kind {
	case "device":
		if !identifier.MatchString(id) {
			return ErrDenied
		}
		tag, err := tx.Exec(ctx, `UPDATE devices SET status='revoked',updated_at=now() WHERE id=$1 AND EXISTS(SELECT 1 FROM installations WHERE device_id=$1 AND project_id=$2)`, id, project)
		e = err
		count = tag.RowsAffected()
		// Devices can span projects: a project administrator cannot globally revoke a shared key.
		var other bool
		if e == nil {
			e = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM installations WHERE device_id=$1 AND project_id<>$2 AND status='active')`, id, project).Scan(&other)
		}
		if other {
			return ErrDenied
		}
		if e == nil {
			_, e = tx.Exec(ctx, `UPDATE installations SET status='revoked' WHERE device_id=$1 AND project_id=$2`, id, project)
		}
	case "installation":
		tag, err := tx.Exec(ctx, `UPDATE installations SET status='revoked' WHERE id=$1 AND project_id=$2`, id, project)
		e = err
		count = tag.RowsAffected()
	case "application":
		tag, err := tx.Exec(ctx, `UPDATE product_applications SET status='revoked' WHERE id=$1 AND project_id=$2`, id, project)
		e = err
		count = tag.RowsAffected()
		if e == nil {
			_, e = tx.Exec(ctx, `UPDATE installations SET status='revoked' WHERE application_id=$1 AND project_id=$2`, id, project)
		}
	case "issuer":
		if _, e = PublicKey(publicKey); e != nil {
			return ErrDenied
		}
		tag, err := tx.Exec(ctx, `UPDATE product_grant_issuers SET public_key=$1 WHERE project_id=$2 AND status='active'`, publicKey, project)
		e = err
		count = tag.RowsAffected()
	default:
		return ErrDenied
	}
	if e != nil {
		return e
	}
	if count == 0 {
		return ErrDenied
	}
	if kind != "issuer" {
		_, e = tx.Exec(ctx, `UPDATE deliveries d SET status='failed',last_error='authority_revoked',updated_at=now() FROM installations i WHERE d.installation_id=i.id AND i.project_id=$1 AND (i.status='revoked' OR EXISTS(SELECT 1 FROM devices v WHERE v.id=i.device_id AND v.status='revoked')) AND d.status IN('queued','sent')`, project)
		if e != nil {
			return e
		}
	}
	if e = audit(ctx, tx, project, "authority."+kind, id); e != nil {
		return e
	}
	return tx.Commit(ctx)
}
