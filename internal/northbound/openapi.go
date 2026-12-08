// SPDX-License-Identifier: AGPL-3.0-only

package northbound

import (
	"pushservice/internal/productenrollment"
	"pushservice/sdk/backend"
	"reflect"
	"strings"
	"time"
)

func Specification() map[string]any {
	schemas := map[string]any{}
	var schema func(reflect.Type) any
	schema = func(t reflect.Type) any {
		if t.Kind() == reflect.Pointer {
			return map[string]any{"anyOf": []any{schema(t.Elem()), map[string]any{"type": "null"}}}
		}
		if t == reflect.TypeOf(time.Time{}) {
			return map[string]any{"type": "string", "format": "date-time"}
		}
		switch t.Kind() {
		case reflect.String:
			return map[string]any{"type": "string"}
		case reflect.Bool:
			return map[string]any{"type": "boolean"}
		case reflect.Int, reflect.Int64:
			return map[string]any{"type": "integer", "format": "int64"}
		case reflect.Map:
			return map[string]any{"type": "object", "additionalProperties": schema(t.Elem())}
		case reflect.Slice:
			return map[string]any{"type": "array", "items": schema(t.Elem())}
		case reflect.Struct:
			props := map[string]any{}
			required := []string{}
			for i := 0; i < t.NumField(); i++ {
				f := t.Field(i)
				tag := f.Tag.Get("json")
				if tag == "-" {
					continue
				}
				name := strings.Split(tag, ",")[0]
				if name == "" {
					name = f.Name
				}
				props[name] = schema(f.Type)
				if !strings.Contains(tag, "omitempty") {
					required = append(required, name)
				}
			}
			return map[string]any{"type": "object", "properties": props, "required": required, "additionalProperties": false}
		default:
			return map[string]any{}
		}
	}
	types := map[string]any{"SendRequest": SendRequest{}, "BatchRequest": BatchRequest{}, "SendResult": SendResult{}, "Status": Status{}, "CredentialRequest": CredentialRequest{}, "Credential": Credential{}, "WebhookRequest": WebhookRequest{}, "Webhook": Webhook{}, "Topic": Topic{}, "ProjectSettings": ProjectSettings{}, "ProjectCreate": projectCreate{}, "ApplicationCreate": applicationCreate{}, "Configuration": productenrollment.Config{}, "Problem": Problem{}, "EnrollmentRequest": productenrollment.EnrollmentRequest{}, "EnrollmentChallenge": productenrollment.Challenge{}, "EnrollmentReceipt": productenrollment.Receipt{}, "Notification": backend.Notification{}}
	for name, v := range types {
		schemas[name] = schema(reflect.TypeOf(v))
	}
	object := func(props map[string]any, required ...string) any {
		return map[string]any{"type": "object", "properties": props, "required": required, "additionalProperties": false}
	}
	str := map[string]any{"type": "string"}
	schemas["Lifecycle"] = object(map[string]any{"status": map[string]any{"type": "string", "enum": []string{"active", "revoked"}}}, "status")
	schemas["ConfigurationUpdate"] = object(map[string]any{"grant_endpoint": map[string]any{"type": "string", "format": "uri", "pattern": "^https://"}}, "grant_endpoint")
	schemas["IssuerRotation"] = object(map[string]any{"public_key": str}, "public_key")
	schemas["TokenHash"] = object(map[string]any{"token_sha256": map[string]any{"type": "string", "pattern": "^[a-f0-9]{64}$"}}, "token_sha256")
	schemas["TopicRequest"] = object(map[string]any{"application_id": str, "name": map[string]any{"type": "string", "minLength": 1, "maxLength": 128}}, "application_id", "name")
	schemas["Members"] = object(map[string]any{"installation_ids": map[string]any{"type": "array", "minItems": 1, "maxItems": 100, "uniqueItems": true, "items": str}}, "installation_ids")
	schemas["Project"] = map[string]any{"type": "object", "properties": map[string]any{"project_id": str, "active": map[string]any{"type": "boolean"}, "settings": map[string]any{"$ref": "#/components/schemas/ProjectSettings"}}, "required": []string{"project_id"}, "additionalProperties": false}
	schemas["Application"] = map[string]any{"type": "object", "properties": map[string]any{"application_id": str, "package_name": str, "signing_cert_sha256": str, "provider_id": str, "grant_endpoint": str, "status": str}, "required": []string{"application_id", "status"}, "additionalProperties": false}
	schemas["Installation"] = object(map[string]any{"installation_id": str, "application_id": str, "status": str, "created_at": map[string]any{"type": "string", "format": "date-time"}}, "installation_id", "application_id", "status", "created_at")
	schemas["Event"] = schema(reflect.TypeOf(backend.Event{}))
	schemas["Event"].(map[string]any)["properties"].(map[string]any)["first_write_at"].(map[string]any)["description"] = "Present only when a single successful attempt is observed: actual last_attempt_at at attempt_count1. Never sent_at/preparation; otherwise unknown and omitted."
	schemas["Result"] = map[string]any{"type": "object", "properties": map[string]any{"id": str, "status": str}, "required": []string{"status"}, "additionalProperties": false}
	schemas["Operation"] = object(map[string]any{"operation_id": str, "http_status": map[string]any{"type": "integer"}, "result": map[string]any{}}, "operation_id", "http_status", "result")
	schemas["WebhookDelivery"] = schema(reflect.TypeOf(backend.WebhookDelivery{}))
	schemas["Audit"] = object(map[string]any{"id": map[string]any{"type": "integer"}, "actor": str, "action": str, "resource_id": str, "created_at": map[string]any{"type": "string", "format": "date-time"}}, "id", "actor", "action", "resource_id", "created_at")
	pageTypes := map[string]string{"listProjects": "Project", "listApplications": "Application", "listInstallations": "Installation", "listCredentials": "Credential", "listMessages": "Status", "listTopics": "Topic", "listGroups": "Topic", "listTopicMembers": "Installation", "listGroupMembers": "Installation", "listWebhooks": "Webhook", "listWebhookDeliveries": "WebhookDelivery", "listEvents": "Event", "listAudit": "Audit"}
	for operation, item := range pageTypes {
		schemas[operation+"Page"] = object(map[string]any{"items": map[string]any{"type": "array", "maxItems": 100, "items": map[string]any{"$ref": "#/components/schemas/" + item}}, "next_cursor": str}, "items")
	}
	schemas["Page"] = object(map[string]any{"items": map[string]any{"type": "array", "maxItems": 100, "items": map[string]any{"type": "object"}}, "next_cursor": str}, "items")
	schemas["Error"] = object(map[string]any{"error": map[string]any{"$ref": "#/components/schemas/Problem"}}, "error")
	send := schemas["SendRequest"].(map[string]any)["properties"].(map[string]any)
	target := send["target"].(map[string]any)
	target["oneOf"] = []any{map[string]any{"required": []string{"installation_id"}}, map[string]any{"required": []string{"topic_id"}}, map[string]any{"required": []string{"group_id"}}}
	send["ttl_seconds"] = map[string]any{"type": "integer", "minimum": 1, "maximum": 2419200}
	send["priority"] = map[string]any{"type": "string", "enum": []string{"normal", "high"}}
	send["collapse_key"] = map[string]any{"type": "string", "maxLength": 128}
	// Explicit null scheduled_at has the same immediate-admission meaning as omission.
	// Keep the published nullable pointer contract aligned with the runtime.
	send["scheduled_at"] = map[string]any{"anyOf": []any{map[string]any{"type": "string", "format": "date-time"}, map[string]any{"type": "null"}}, "description": "At most30days ahead; null/omission means immediate admission."}
	send["application_id"] = map[string]any{"type": "string", "pattern": "^[A-Za-z0-9_-]{1,128}$"}
	for _, name := range []string{"installation_id", "topic_id", "group_id"} {
		target["properties"].(map[string]any)[name] = map[string]any{"type": "string", "pattern": "^[A-Za-z0-9_-]{1,128}$"}
	}
	credentialProps := schemas["CredentialRequest"].(map[string]any)["properties"].(map[string]any)
	credentialProps["token_sha256"] = map[string]any{"type": "string", "pattern": "^[a-f0-9]{64}$"}
	credentialProps["capabilities"] = map[string]any{"type": "array", "minItems": 1, "maxItems": len(Capabilities), "uniqueItems": true, "items": map[string]any{"type": "string", "enum": Capabilities}}
	settings := schemas["ProjectSettings"].(map[string]any)["properties"].(map[string]any)
	settings["daily_quota"] = map[string]any{"type": "integer", "minimum": 1, "maximum": 10000}
	settings["retained_quota"] = map[string]any{"type": "integer", "minimum": 1, "maximum": 100000}

	batch := schemas["BatchRequest"].(map[string]any)["properties"].(map[string]any)["messages"].(map[string]any)
	batch["items"] = map[string]any{"$ref": "#/components/schemas/SendRequest"}
	batch["minItems"] = 1
	batch["maxItems"] = 100
	paths := map[string]any{}
	eps := append([]Endpoint{}, Endpoints...)
	eps = append(eps, Endpoint{"POST", "/v4/enrollment/challenge", "enrollmentChallenge", "grant", "EnrollmentRequest", "EnrollmentChallenge"}, Endpoint{"POST", "/v4/enrollment/complete", "enrollmentComplete", "grant", "EnrollmentRequest", "EnrollmentReceipt"})
	for _, ep := range eps {
		if _, ok := pageTypes[ep.ID]; ok {
			ep.Response = ep.ID + "Page"
		}
		params := []any{}
		for _, part := range strings.Split(ep.Path, "/") {
			if strings.HasPrefix(part, "{") {
				params = append(params, map[string]any{"name": strings.Trim(part, "{}"), "in": "path", "required": true, "schema": map[string]any{"type": "string", "pattern": "^[A-Za-z0-9_-]{1,128}$"}})
			}
		}
		if ep.Method != "GET" && ep.Capability != "grant" {
			params = append(params, map[string]any{"name": "Idempotency-Key", "in": "header", "required": true, "schema": map[string]any{"type": "string", "pattern": "^[A-Za-z0-9_-]{1,128}$"}})
		}
		if strings.HasPrefix(ep.ID, "list") {
			for _, name := range queryParameters(ep.ID) {
				typ := any(map[string]any{"type": "string"})
				if name == "limit" {
					typ = map[string]any{"type": "integer", "minimum": 1, "maximum": 100, "default": 50}
				}
				params = append(params, map[string]any{"name": name, "in": "query", "schema": typ})
			}
		}
		success := "200"
		if strings.HasPrefix(ep.ID, "create") {
			success = "201"
		}
		if ep.ID == "sendMessage" {
			success = "202"
		}
		responses := map[string]any{success: map[string]any{"description": "Durable operation result, not Device ACK. See semantic contract.", "content": map[string]any{"application/json": map[string]any{"schema": map[string]any{"$ref": "#/components/schemas/" + ep.Response}}}}}
		for _, code := range []string{"400", "401", "403", "404", "405", "409", "413", "422", "429", "503"} {
			responses[code] = map[string]any{"description": "Structured error; retry only retryable errors with the same operation key and body.", "content": map[string]any{"application/json": map[string]any{"schema": map[string]any{"$ref": "#/components/schemas/Error"}}}}
		}
		op := map[string]any{"operationId": ep.ID, "parameters": params, "responses": responses, "security": []any{map[string]any{"bearerAuth": []string{}}}, "x-required-capability": ep.Capability}
		if ep.Request != "" {
			op["requestBody"] = map[string]any{"required": true, "content": map[string]any{"application/json": map[string]any{"schema": map[string]any{"$ref": "#/components/schemas/" + ep.Request}}}}
		}
		if ep.Capability == "grant" {
			op["security"] = []any{}
			op["description"] = "Core enrollment: signed body-bound grant and device key proof, not an ordinary backend identity API. Existing /v3 aliases remain."
		}
		item, ok := paths[ep.Path].(map[string]any)
		if !ok {
			item = map[string]any{}
			paths[ep.Path] = item
		}
		item[strings.ToLower(ep.Method)] = op
	}
	return map[string]any{"openapi": "3.1.0", "jsonSchemaDialect": "https://spec.openapis.org/oas/3.1/dialect/base", "info": map[string]any{"title": "System Push Northbound", "version": "4.0.0", "description": "At-least-once; acceptance/preparation/Device ACK are distinct. App ACK unsupported. Public body64KiB, payload12KiB, batch/fanout100. HTTPS edge required; backend loopback only. Full semantics in docs/northbound-v4.md."}, "servers": []any{map[string]any{"url": "https://system-push.example"}}, "paths": paths, "components": map[string]any{"schemas": schemas, "securitySchemes": map[string]any{"bearerAuth": map[string]any{"type": "http", "scheme": "bearer"}}}}
}
