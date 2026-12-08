// SPDX-License-Identifier: AGPL-3.0-only

// Package northbound implements the versioned product API over the existing M2 engine.
package northbound

import (
	"pushservice/sdk/backend"
)

const MaxBatch = 100

var Capabilities = []string{"message.send", "message.read", "installation.read", "installation.manage", "application.read", "application.manage", "project.read", "project.manage", "credential.manage", "topic.read", "topic.manage", "webhook.read", "webhook.manage", "event.read"}

type Principal struct {
	Project, Application, Credential string
	Capabilities                     []string
	Root                             bool
}

func (p Principal) Allows(cap string) bool {
	if p.Root {
		return true
	}
	for _, v := range p.Capabilities {
		if v == cap {
			return true
		}
	}
	return false
}

type Target = backend.Target
type SendRequest = backend.SendRequest
type BatchRequest = backend.BatchRequest
type Item = backend.Item
type SendResult = backend.SendResult
type Status = backend.DeliveryStatus
type Problem struct {
	Code      string `json:"code"`
	Message   string `json:"message"`
	Retryable bool   `json:"retryable"`
	RequestID string `json:"request_id"`
}
type Error struct {
	Status int
	Code   string
}

func (e *Error) Error() string          { return e.Code }
func bad(status int, code string) error { return &Error{status, code} }

type Page struct {
	Items      any    `json:"items"`
	NextCursor string `json:"next_cursor,omitempty"`
}
type Topic = backend.Topic
type CredentialRequest = backend.CredentialRequest
type Credential = backend.Credential
type WebhookRequest = backend.WebhookRequest
type Webhook = backend.Webhook
type ProjectSettings = backend.ProjectSettings
