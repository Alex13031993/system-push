// SPDX-License-Identifier: Apache-2.0

package backend

import "time"

type Notification struct {
	Title     string `json:"title,omitempty"`
	Body      string `json:"body,omitempty"`
	ChannelID string `json:"channel_id,omitempty"`
}
type Target struct {
	InstallationID string `json:"installation_id,omitempty"`
	TopicID        string `json:"topic_id,omitempty"`
	GroupID        string `json:"group_id,omitempty"`
}
type SendRequest struct {
	ApplicationID string            `json:"application_id"`
	Target        Target            `json:"target"`
	Notification  Notification      `json:"notification,omitempty"`
	Data          map[string]string `json:"data,omitempty"`
	TTLSeconds    int               `json:"ttl_seconds"`
	Priority      string            `json:"priority"`
	CollapseKey   string            `json:"collapse_key,omitempty"`
	ScheduledAt   *time.Time        `json:"scheduled_at,omitempty"`
}
type BatchRequest struct {
	Messages []SendRequest `json:"messages"`
}
type Item struct {
	Index          int    `json:"index"`
	InstallationID string `json:"installation_id,omitempty"`
	MessageID      string `json:"message_id,omitempty"`
	Status         string `json:"status,omitempty"`
	Error          string `json:"error,omitempty"`
}
type SendResult struct {
	OperationID string `json:"operation_id"`
	Accepted    int    `json:"accepted_count"`
	Failed      int    `json:"failed_count"`
	Results     []Item `json:"results"`
}
type DeliveryStatus struct {
	MessageID               string     `json:"message_id"`
	ApplicationID           string     `json:"application_id"`
	InstallationID          string     `json:"installation_id"`
	State                   string     `json:"state"`
	AcceptedAt              time.Time  `json:"accepted_at"`
	ScheduledAt             time.Time  `json:"scheduled_at"`
	ExpiresAt               time.Time  `json:"expires_at"`
	Prepared                bool       `json:"prepared"`
	Enqueued                bool       `json:"enqueued"`
	EnqueuedAt              *time.Time `json:"enqueued_at,omitempty"`
	PreparationObservedAt   *time.Time `json:"preparation_observed_at,omitempty"`
	AttemptCount            int        `json:"attempt_count"`
	SuccessfulWriteObserved bool       `json:"successful_write_observed"`
	LastWriteAt             *time.Time `json:"last_write_at,omitempty"`
	DeviceAcknowledgedAt    *time.Time `json:"device_acknowledged_at,omitempty"`
	AppACK                  string     `json:"app_ack"`
	Retry                   string     `json:"retry"`
	Failure                 string     `json:"failure,omitempty"`
}
type ProjectSettings struct {
	Active        bool `json:"active"`
	DailyQuota    int  `json:"daily_quota"`
	RetainedQuota int  `json:"retained_quota"`
}
type ProjectCreate struct {
	ProjectID      string `json:"project_id"`
	GrantPublicKey string `json:"grant_public_key"`
}
type Project struct {
	ProjectID string           `json:"project_id"`
	Active    bool             `json:"active,omitempty"`
	Settings  *ProjectSettings `json:"settings,omitempty"`
}
type ApplicationCreate struct {
	ID            string `json:"application_id"`
	Package       string `json:"package_name"`
	Certificate   string `json:"signing_cert_sha256"`
	Provider      string `json:"provider_id"`
	GrantEndpoint string `json:"grant_endpoint"`
}
type Application struct {
	ID            string `json:"application_id"`
	Package       string `json:"package_name,omitempty"`
	Certificate   string `json:"signing_cert_sha256,omitempty"`
	Provider      string `json:"provider_id,omitempty"`
	GrantEndpoint string `json:"grant_endpoint,omitempty"`
	Status        string `json:"status"`
}
type CredentialRequest struct {
	ApplicationID string   `json:"application_id,omitempty"`
	TokenHash     string   `json:"token_sha256"`
	Capabilities  []string `json:"capabilities"`
}
type Credential struct {
	ID            string   `json:"id"`
	ApplicationID string   `json:"application_id,omitempty"`
	Capabilities  []string `json:"capabilities"`
	Revoked       bool     `json:"revoked"`
}
type Installation struct {
	ID            string    `json:"installation_id"`
	ApplicationID string    `json:"application_id"`
	Status        string    `json:"status"`
	CreatedAt     time.Time `json:"created_at"`
}
type TopicRequest struct {
	ApplicationID string `json:"application_id"`
	Name          string `json:"name"`
}
type Topic struct {
	ID            string `json:"id"`
	ApplicationID string `json:"application_id"`
	Name          string `json:"name"`
	Kind          string `json:"kind"`
	Active        bool   `json:"active"`
}
type WebhookRequest struct {
	ApplicationID string `json:"application_id"`
	URL           string `json:"url"`
	Secret        string `json:"secret"`
}
type Webhook struct {
	ID            string `json:"id"`
	ApplicationID string `json:"application_id"`
	URL           string `json:"url"`
	Version       int    `json:"key_version"`
	Active        bool   `json:"active"`
}
type Event struct {
	ID                    string     `json:"event_id"`
	Type                  string     `json:"type"`
	ProjectID             string     `json:"project_id"`
	ApplicationID         string     `json:"application_id"`
	MessageID             string     `json:"message_id"`
	ObservedAt            time.Time  `json:"observed_at"`
	AttemptCount          int        `json:"attempt_count"`
	AppACK                string     `json:"app_ack"`
	Observation           string     `json:"observation"`
	AcceptedAt            time.Time  `json:"accepted_at"`
	ScheduledAt           time.Time  `json:"scheduled_at"`
	ExpiresAt             time.Time  `json:"expires_at"`
	EnqueuedAt            *time.Time `json:"enqueued_at,omitempty"`
	PreparationObservedAt *time.Time `json:"preparation_observed_at,omitempty"`
	// FirstWriteAt is present only when the observer can prove the first successful write.
	FirstWriteAt         *time.Time `json:"first_write_at,omitempty"`
	LastWriteAt          *time.Time `json:"last_write_at,omitempty"`
	DeviceAcknowledgedAt *time.Time `json:"device_acknowledged_at,omitempty"`
}
type WebhookDelivery struct {
	ID           int64   `json:"id"`
	EventID      string  `json:"event_id"`
	State        string  `json:"state"`
	AttemptCount int     `json:"attempt_count"`
	LastError    *string `json:"last_error"`
}
type ListOptions struct {
	Limit                                    int
	Cursor, ApplicationID, Status, MessageID string
}
type Page[T any] struct {
	Items      []T    `json:"items"`
	NextCursor string `json:"next_cursor,omitempty"`
}
type Operation struct {
	ID         string `json:"operation_id"`
	HTTPStatus int    `json:"http_status"`
	Result     any    `json:"result"`
}
type PublicConfig struct {
	Version int `json:"config_version"`
	Project struct {
		ID string `json:"project_id"`
	} `json:"project"`
	Application struct {
		ID          string `json:"application_id"`
		Package     string `json:"package_name"`
		Certificate string `json:"signing_cert_sha256"`
	} `json:"application"`
	Service struct {
		Provider   string `json:"provider_id"`
		APIVersion int    `json:"api_version"`
	} `json:"service"`
	Enrollment struct {
		Endpoint string `json:"endpoint"`
	} `json:"enrollment"`
	Policy struct {
		Allowed        []string `json:"allowed"`
		Preferred      string   `json:"preferred"`
		GoogleFallback bool     `json:"allow_google_fallback"`
	} `json:"transport_policy"`
}

func (r WebhookRequest) String() string   { return "SystemPush WebhookRequest{secret:REDACTED}" }
func (r WebhookRequest) GoString() string { return r.String() }

type AuditRecord struct {
	ID         int64     `json:"id"`
	Actor      string    `json:"actor"`
	Action     string    `json:"action"`
	ResourceID string    `json:"resource_id"`
	CreatedAt  time.Time `json:"created_at"`
}
