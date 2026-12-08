// SPDX-License-Identifier: AGPL-3.0-only

package core

import "time"

type Installation struct {
	ID            string    `json:"installation_id"`
	ProjectID     string    `json:"project_id,omitempty"`
	ApplicationID string    `json:"application_id,omitempty"`
	PublicKey     string    `json:"-"`
	DeviceID      string    `json:"device_id,omitempty"`
	Status        string    `json:"status"`
	CreatedAt     time.Time `json:"created_at"`
}

type Device struct {
	ID         string     `json:"device_id"`
	PublicKey  string     `json:"-"`
	Status     string     `json:"status"`
	CreatedAt  time.Time  `json:"created_at"`
	UpdatedAt  time.Time  `json:"updated_at"`
	LastSeenAt *time.Time `json:"last_seen_at,omitempty"`
}

type Notification struct {
	Title     string `json:"title"`
	Body      string `json:"body"`
	ChannelID string `json:"channel_id"`
}

type Message struct {
	ID             string            `json:"message_id"`
	ProjectID      string            `json:"project_id,omitempty"`
	InstallationID string            `json:"installation_id,omitempty"`
	Notification   Notification      `json:"notification,omitempty"`
	Data           map[string]string `json:"data,omitempty"`
	TTLSeconds     int               `json:"ttl_seconds,omitempty"`
	Priority       string            `json:"priority,omitempty"`
	CollapseKey    string            `json:"collapse_key,omitempty"`
	Status         string            `json:"status"`
	CreatedAt      time.Time         `json:"created_at,omitempty"`
	ExpiresAt      time.Time         `json:"expires_at,omitempty"`
}

type RegisterInstallation struct {
	ProjectID     string `json:"project_id"`
	ApplicationID string `json:"application_id"`
	PublicKey     string `json:"public_key"`
}

type SendMessage struct {
	ProjectID string `json:"project_id"`
	Target    struct {
		InstallationID string `json:"installation_id"`
	} `json:"target"`
	Notification Notification      `json:"notification"`
	Data         map[string]string `json:"data"`
	TTLSeconds   int               `json:"ttl_seconds"`
	Priority     string            `json:"priority"`
	CollapseKey  string            `json:"collapse_key"`
}
