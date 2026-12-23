package httpx

import (
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/core/yamltext"
)

// FromResponse is an API error for a failed response, from the service's error body when
// it has one.
//
// hints gives the hint for an error code the API is known to give, or for a status
// ("HTTP 401") when its errors carry no code, before the general ones.
func FromResponse(name string, response *http.Response, body []byte, hints map[string]string) *errs.Error {
	var decoded any
	_ = json.Unmarshal(body, &decoded)
	code, message, requestID := errorFields(decoded, body)
	if requestID == "" {
		requestID = response.Header.Get("request-id")
	}
	if requestID == "" {
		requestID = response.Header.Get("x-ms-request-id")
	}
	status := response.StatusCode
	detail := ""
	if message != "" {
		detail = Readable(message)
	}
	if detail == "" {
		detail = http.StatusText(status)
	}
	if detail == "" {
		detail = "request failed"
	}
	text := fmt.Sprintf("%s: HTTP %d", name, status)
	if code != "" {
		text += " " + code
	}
	text += ": " + detail
	if requestID != "" {
		text += " (request-id " + requestID + ")"
	}
	err := errs.APIf("%s", text)
	err.Status, err.Code, err.RequestID = status, code, requestID
	challenge := strings.ToLower(response.Header.Get("WWW-Authenticate"))
	if status == http.StatusUnauthorized && strings.Contains(challenge, "insufficient_claims") {
		// Continuous access evaluation: the token was revoked, or a policy changed.
		err.Hint = "the service revoked the token or wants a sign-in that meets a Conditional " +
			"Access policy (a claims challenge); sign in again"
		return err
	}
	if code != "" {
		err.Hint = hints[code]
	}
	if err.Hint == "" {
		err.Hint = hints[fmt.Sprintf("HTTP %d", status)]
	}
	if err.Hint == "" {
		err.Hint = generalHint(status, strings.ToLower(text))
	}
	return err
}

// errorFields is the (code, message, request id) of an error body, in the shapes
// services send: Graph, Defender, ARM and Key Vault send {"error": {"code", "message"}},
// and ServiceNow {"error": {"message", "detail"}}, whose detail is added; the Entra token
// endpoint {"error": "<code>", "error_description": "..."}; Jira
// {"errorMessages": [...], "errors": {"<field>": "..."}}, and Confluence
// {"errors": [{"title", "detail"}]}. Kusto and Log Analytics nest the specific reason in
// "innererror", which is taken instead (kustoFields). raw is the body as it was sent, for
// the order of what Jira says of each field.
func errorFields(body any, raw []byte) (code, message, requestID string) {
	object, ok := body.(map[string]any)
	if !ok {
		return "", "", ""
	}
	switch value := object["error"].(type) {
	case map[string]any:
		if _, nested := value["innererror"].(map[string]any); nested {
			code, message = kustoFields(value)
			return code, message, ""
		}
		code, _ = value["code"].(string)
		message, _ = value["message"].(string)
		detail, _ := value["detail"].(string)
		if detail = strings.TrimSpace(detail); message != "" && detail != "" && detail != message {
			// ServiceNow's message is general ("Operation Failed"); its detail says why.
			message += ": " + detail
		}
		if inner, isObject := value["innerError"].(map[string]any); isObject {
			requestID, _ = inner["request-id"].(string)
		}
		return code, message, requestID
	case string:
		description, _ := object["error_description"].(string)
		// The first line carries the AADSTS code and the reason; the rest is trace ids.
		first, _, _ := strings.Cut(strings.TrimSpace(description), "\n")
		return value, strings.TrimSpace(first), ""
	}
	return "", atlassianMessage(object, raw), ""
}

var (
	kustoPlace     = regexp.MustCompile(`\[line:position=(\d+):(\d+)\]`)
	kustoPlaceSaid = regexp.MustCompile(`(?s)^(.*) \(line (\d+), position (\d+)\)$`)
)

// KustoPlace is a Kusto error's message split from the place in the query it names, as
// kustoFields writes it: the message, the line and the position on that line, each
// counted from 1; false when it names no place.
func KustoPlace(message string) (text string, line, position int, ok bool) {
	said := kustoPlaceSaid.FindStringSubmatch(message)
	if said == nil {
		return "", 0, 0, false
	}
	line, lineErr := strconv.Atoi(said[2])
	position, positionErr := strconv.Atoi(said[3])
	if lineErr != nil || positionErr != nil {
		return "", 0, 0, false
	}
	return said[1], line, position, true
}

// kustoFields is the code and message of a Kusto error: the innermost "innererror"'s,
// since the outer ones only say the request failed ("Request is invalid and cannot be
// executed"), with the line and position of a syntax error, which only its "@message"
// gives.
func kustoFields(failure map[string]any) (code, message string) {
	inner := failure
	for {
		deeper, nested := inner["innererror"].(map[string]any)
		if !nested {
			break
		}
		inner = deeper
	}
	code, _ = inner["code"].(string)
	message, said := inner["message"].(string)
	if !said {
		// Key Vault nests a code alone, and says the rest (the address refused) outside it.
		message, _ = failure["message"].(string)
	}
	full, _ := inner["@message"].(string)
	if place := kustoPlace.FindStringSubmatch(full); message != "" && place != nil {
		message = fmt.Sprintf("%s (line %s, position %s)", message, place[1], place[2])
	}
	return code, message
}

// atlassianMessage is what Jira or Confluence said was wrong: Jira's general messages,
// then what it says of each field, under the field's name and in the order it was sent;
// else the title and detail of Confluence's first error. Empty when nothing was said.
func atlassianMessage(body map[string]any, raw []byte) string {
	var said []string
	messages, _ := body["errorMessages"].([]any)
	for _, message := range messages {
		if text, isText := message.(string); isText {
			said = append(said, text)
		}
	}
	if reasons, ok := body["errors"].(map[string]any); ok {
		// Jira says what is wrong with a field under the field's name.
		for _, name := range keysAsSent(raw, "errors") {
			if why, isText := reasons[name].(string); isText {
				said = append(said, name+": "+why)
			}
		}
	}
	if len(said) > 0 {
		return strings.Join(said, "; ")
	}
	if errors, ok := body["errors"].([]any); ok && len(errors) > 0 {
		if first, isObject := errors[0].(map[string]any); isObject {
			var parts []string
			for _, key := range []string{"title", "detail"} {
				if text, isText := first[key].(string); isText && text != "" {
					parts = append(parts, text)
				}
			}
			return strings.Join(parts, ": ")
		}
	}
	return ""
}

// keysAsSent is the keys of the object under name in a JSON object's text, each once, in
// the order they were written: a decoded map has no order, and the one a service chose is
// the one a person reads.
func keysAsSent(raw []byte, name string) []string {
	decoded, _ := yamltext.Decode(raw, true)
	object, _ := decoded.(yamltext.Ordered)
	var inner yamltext.Ordered
	for _, pair := range object {
		if pair.Key == name {
			// A name written twice holds what was written last, as the decoded map does.
			inner, _ = pair.Value.(yamltext.Ordered)
		}
	}
	var keys []string
	for _, pair := range inner {
		if !slices.Contains(keys, pair.Key) {
			keys = append(keys, pair.Key)
		}
	}
	return keys
}

// Readable is one readable line from a service error message.
//
// Some services put a JSON document inside the message (Graph's PIM errors, Intune, which
// nests two deep); those are unwrapped to their inner code and message. Line breaks are
// flattened, and the result is capped so one error cannot flood a terminal.
func Readable(message string) string {
	var codes []string
	text := strings.TrimSpace(message)
	for range 3 {
		if !strings.HasPrefix(text, "{") {
			break
		}
		var inner map[string]any
		if json.Unmarshal([]byte(text), &inner) != nil {
			break
		}
		for _, key := range []string{"errorCode", "ErrorCode", "code"} {
			if code, ok := inner[key].(string); ok && code != "" {
				codes = append(codes, code)
				break
			}
		}
		found, ok := inner["message"].(string)
		if !ok {
			found, ok = inner["Message"].(string)
		}
		if !ok {
			text = ""
			break
		}
		text = strings.TrimSpace(found)
	}
	flat := strings.Join(strings.Fields(text), " ")
	parts := codes
	if flat != "" {
		parts = append(parts, flat)
	}
	readable := []rune(strings.Join(parts, ": "))
	if len(readable) > 400 {
		return string(readable[:397]) + "..."
	}
	return string(readable)
}

func generalHint(status int, text string) string {
	switch {
	case status == 403 && strings.Contains(text, "suspended"):
		return "the service is suspended in this tenant, usually because its licence or trial ended"
	case status == 403 && (strings.Contains(text, "client address is not authorized") || strings.Contains(text, "forbiddenbyfirewall")):
		return "the resource's firewall does not allow this machine's IP address"
	case (status == 401 || status == 403) && (strings.Contains(text, "forbidden") || strings.Contains(text, "permission")):
		return "the token was accepted but lacks the permission this call needs"
	case status == 401:
		return "the API rejected the token; check its audience, tenant and expiry"
	case status == 403:
		return "the signed-in identity lacks a role or permission for this call"
	}
	return ""
}
