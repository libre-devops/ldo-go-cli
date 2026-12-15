package graphfake

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/libre-devops/ldo-go-cli/internal/fakes/httpfake"
)

const incidentsPath = "/v1.0/security/incidents/"

// Incident is a Graph security incident created at created, with alerts: one somebody
// has, tagged by hand, and not yet classified.
func Incident(id, severity, status string, created time.Time, alerts ...map[string]any) map[string]any {
	value := make([]any, len(alerts))
	for index, alert := range alerts {
		value[index] = alert
	}
	return map[string]any{"id": id, "displayName": "Incident " + id, "severity": severity, "status": status,
		"createdDateTime": created.UTC().Format(time.RFC3339), "lastUpdateDateTime": created.UTC().Format(time.RFC3339),
		"assignedTo": "ana@corp.example", "classification": "unknown", "determination": "unknown",
		"incidentWebUrl": "https://security.microsoft.com/incidents/" + id,
		"customTags":     []any{"patching"}, "alerts": value}
}

// IncidentAlert is an alert in an incident, from source, naming a device and a user.
func IncidentAlert(id, source string) map[string]any {
	return map[string]any{"id": id, "title": "Alert " + id, "severity": "high", "status": "new", "serviceSource": source,
		"createdDateTime": "2026-09-24T09:00:00Z", "evidence": []any{
			map[string]any{"@odata.type": "#microsoft.graph.security.deviceEvidence", "deviceDnsName": "web01.corp.example"},
			map[string]any{"@odata.type": "#microsoft.graph.security.userEvidence", "userAccount": map[string]any{"accountName": "ana"}},
			"not an object",
		}}
}

// NewIncident is incident number as Graph returns one nobody has worked on: active, of
// high severity, with no owner, classification or tags, and one alert from Defender for
// Endpoint. extra is the properties that differ, each in place of its own.
func NewIncident(number int, extra map[string]any) map[string]any {
	id := fmt.Sprint(number)
	record := map[string]any{"id": id, "displayName": "Incident " + id, "severity": "high", "status": "active",
		"createdDateTime": "2026-09-24T09:00:00Z", "lastUpdateDateTime": "2026-09-24T09:00:00Z",
		"assignedTo": nil, "classification": "unknown", "determination": "unknown",
		"incidentWebUrl": "https://security.microsoft.com/incidents/" + id,
		"customTags":     []any{}, "systemTags": []any{},
		"alerts": []any{map[string]any{"id": "da-microsoftDefenderForEndpoint-high", "title": "high alert from microsoftDefenderForEndpoint",
			"severity": "high", "status": "new", "serviceSource": "microsoftDefenderForEndpoint", "detectionSource": "antivirus",
			"createdDateTime": "2026-09-24T09:00:00Z", "evidence": []any{}}}}
	for key, value := range extra {
		record[key] = value
	}
	return record
}

// IncidentChange is one change an IncidentQueue was asked for: the method, the incident's
// id, and the body as it was sent, so the order of its properties is seen too.
type IncidentChange struct {
	Method string
	ID     string
	Body   string
}

// IncidentQueue is incidents that can be read and changed, as Graph's security API serves
// them. A request it has no answer for fails the test.
type IncidentQueue struct {
	// Me is who is signed in: empty for an app, which Graph has no /me for.
	Me string
	// Refuse maps an incident's id to the reply a change to it gets instead.
	Refuse map[string]httpfake.Reply

	t       testing.TB
	mu      sync.Mutex
	records map[string]map[string]any
	read    []string
	sent    []IncidentChange
}

// NewIncidentQueue is a queue holding records, each by its id, with Ana signed in.
func NewIncidentQueue(t testing.TB, records ...map[string]any) *IncidentQueue {
	queue := &IncidentQueue{Me: "ana@corp.example", Refuse: map[string]httpfake.Reply{}, t: t, records: map[string]map[string]any{}}
	for _, record := range records {
		id, _ := record["id"].(string)
		queue.records[id] = record
	}
	return queue
}

// Read is each incident read, as the address asked for.
func (q *IncidentQueue) Read() []string {
	q.mu.Lock()
	defer q.mu.Unlock()
	return append([]string(nil), q.read...)
}

// Sent is each change asked for, in order, the refused ones too.
func (q *IncidentQueue) Sent() []IncidentChange {
	q.mu.Lock()
	defer q.mu.Unlock()
	return append([]IncidentChange(nil), q.sent...)
}

// Handler answers one request: who is signed in, an incident read, or one changed.
func (q *IncidentQueue) Handler(request *http.Request) httpfake.Reply {
	q.mu.Lock()
	defer q.mu.Unlock()
	path := request.URL.Path
	if path == "/v1.0/me" {
		if q.Me == "" {
			return httpfake.GraphError(http.StatusBadRequest, "BadRequest", "/me needs a user")
		}
		return httpfake.JSON(map[string]any{"userPrincipalName": q.Me})
	}
	number, rest, _ := strings.Cut(strings.TrimPrefix(path, incidentsPath), "/")
	// Graph is only ever asked for an id written one way.
	if !strings.HasPrefix(path, incidentsPath) || number != strings.TrimLeft(number, "0") {
		return q.unexpected(request)
	}
	record, found := q.records[number]
	if !found {
		return httpfake.GraphError(http.StatusNotFound, "NotFound", "no such incident")
	}
	if request.Method == http.MethodGet && rest == "" {
		q.read = append(q.read, request.URL.String())
		return httpfake.JSON(record)
	}
	return q.change(request, number, rest, record)
}

// change notes a change asked for, and makes it unless it is one to refuse.
func (q *IncidentQueue) change(request *http.Request, number, rest string, record map[string]any) httpfake.Reply {
	text := requestBody(request)
	q.sent = append(q.sent, IncidentChange{Method: request.Method, ID: number, Body: text})
	if refusal, refused := q.Refuse[number]; refused {
		return refusal
	}
	var body map[string]any
	if err := json.Unmarshal([]byte(text), &body); err != nil {
		q.t.Errorf("%s %s was sent a body that is not a JSON object: %q", request.Method, request.URL, text)
		return httpfake.GraphError(http.StatusBadRequest, "BadRequest", "not JSON")
	}
	switch {
	case request.Method == http.MethodPatch && rest == "":
		for key, value := range body {
			record[key] = value
		}
		return httpfake.JSON(record)
	case request.Method == http.MethodPost && rest == "comments":
		comments, _ := record["comments"].([]any)
		comments = append(comments, map[string]any{"comment": body["comment"], "createdByDisplayName": q.Me})
		record["comments"] = comments
		return httpfake.JSON(map[string]any{"value": comments})
	}
	return q.unexpected(request)
}

// unexpected fails the test for a request the queue has no answer for.
func (q *IncidentQueue) unexpected(request *http.Request) httpfake.Reply {
	q.t.Errorf("unexpected request %s %s", request.Method, request.URL)
	return httpfake.GraphError(http.StatusNotImplemented, "Unexpected", "unexpected request")
}

// requestBody is a request's body: the fake transport leaves it to be read again.
func requestBody(request *http.Request) string {
	if request.Body == nil {
		return ""
	}
	body, _ := io.ReadAll(request.Body)
	return string(body)
}
