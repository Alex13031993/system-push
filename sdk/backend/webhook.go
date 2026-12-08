// SPDX-License-Identifier: Apache-2.0

package backend

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"time"
)

// VerifyWebhook verifies authenticity and freshness. Persist event_id transactionally
// with application work to deduplicate retries; verification alone is not exactly-once.
func VerifyWebhook(secret []byte, headers http.Header, body []byte, now time.Time) (Event, error) {
	var out Event
	if len(secret) != 32 || len(body) > 65536 {
		return out, errors.New("webhook bounds")
	}
	stamp := headers.Get("X-System-Push-Timestamp")
	seconds, e := strconv.ParseInt(stamp, 10, 64)
	if e != nil || strconv.FormatInt(seconds, 10) != stamp || seconds < now.Unix()-300 || seconds > now.Unix()+300 {
		return out, errors.New("webhook timestamp rejected")
	}
	signature, e := hex.DecodeString(headers.Get("X-System-Push-Signature"))
	if e != nil || len(signature) != 32 {
		return out, errors.New("webhook signature rejected")
	}
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte(stamp + "."))
	mac.Write(body)
	if !hmac.Equal(signature, mac.Sum(nil)) {
		return out, errors.New("webhook signature rejected")
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&out) != nil || decoder.Decode(new(any)) != io.EOF || out.ID == "" || out.MessageID == "" || out.AppACK != "unsupported" || out.Observation != "durable_database_snapshot" {
		return out, errors.New("webhook event rejected")
	}
	return out, nil
}
