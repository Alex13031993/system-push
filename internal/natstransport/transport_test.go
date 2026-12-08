// SPDX-License-Identifier: AGPL-3.0-only

package natstransport

import "testing"

func TestValidEventType(t *testing.T) {
	tests := map[string]bool{
		"message.queued":        true,
		"delivery.acknowledged": true,
		"":                      false,
		".message":              false,
		"message.":              false,
		"message..queued":       false,
		"message.*":             false,
		"message.>":             false,
		"message queued":        false,
	}
	for value, expected := range tests {
		if actual := validEventType(value); actual != expected {
			t.Errorf("validEventType(%q)=%v, want %v", value, actual, expected)
		}
	}
}
