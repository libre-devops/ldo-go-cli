// Package atlassianfake is a fake Atlassian Cloud site: Jira's and Confluence's REST APIs,
// paged as the real ones page them, refusing any request without the right email and API
// token. Its issues can be changed as Jira's can: given to someone, moved along a
// workflow, labelled and commented on.
package atlassianfake

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/libre-devops/ldo-go-cli/internal/fakes/httpfake"
)

// The site and the account the fake knows.
const (
	Site  = "https://contoso.atlassian.net"
	Email = "ana@corp.example"
	Token = "atl-token"
)

// Env is the environment that makes a profile for the site.
var Env = map[string]string{"JIRA_INSTANCE": Site, "JIRA_EMAIL": Email, "JIRA_TOKEN": Token}

// Object is a JSON object.
type Object = map[string]any

// The people the site knows. Bea's privacy settings hide her email, and Cal has left.
var (
	Ana = Object{"accountId": "acc1", "displayName": "Ana", "emailAddress": Email, "active": true}
	Ben = Object{"accountId": "acc2", "displayName": "Ben Brown", "emailAddress": "ben@corp.example", "active": true}
	Bea = Object{"accountId": "acc3", "displayName": "Bea Black", "active": true}
	Cal = Object{"accountId": "acc4", "displayName": "Cal", "emailAddress": "cal@corp.example", "active": false}
)

// move is one move a status allows: a transition's id, its name and where it leads.
type move struct{ id, name, to string }

// workflow is the moves each status allows. Two lead from In Progress to Done, and the
// one from Done back asks for a field with no default.
var workflow = map[string][]move{
	"To Do":       {{"11", "Start", "In Progress"}, {"12", "Start review", "In Review"}},
	"In Progress": {{"21", "Stop", "To Do"}, {"31", "Resolve", "Done"}, {"32", "Won't do", "Done"}},
	"In Review":   {{"31", "Resolve", "Done"}},
	"Done":        {{"41", "Reopen", "To Do"}},
}

// needs is the fields a transition's screen will not go without, by the transition's id.
var needs = map[string]Object{"41": {"customfield_10010": Object{"name": "Reason", "required": true}}}

// notThere is what Jira says of an issue it does not have, or will not show.
func notThere() httpfake.Reply {
	return httpfake.Status(404, Object{"errorMessages": []any{"Issue does not exist or you do not have permission to see it."}})
}

// Document is an Atlassian document of plain paragraphs, as Jira stores a comment.
func Document(lines ...string) Object {
	content := []any{}
	for _, line := range lines {
		content = append(content, Object{"type": "paragraph", "content": []any{Object{"type": "text", "text": line}}})
	}
	return Object{"type": "doc", "version": 1, "content": content}
}

// Change is one change asked of the site: its method, its path after /rest/api/3, and
// the body it was sent, as JSON reads it.
type Change struct {
	Method string
	Path   string
	Body   any
}

// String is the change as one line, its body as JSON with its keys in order, so that two
// changes with the same body read the same however the body was made.
func (c Change) String() string {
	body, _ := json.Marshal(c.Body)
	return c.Method + " " + c.Path + " " + string(body)
}

// IssueRecord is an issue as Jira returns it.
func IssueRecord(key, summary, status, category string, assigned bool) Object {
	number, _ := strconv.Atoi(strings.SplitN(key, "-", 2)[1])
	found := Object{
		"summary": summary, "status": Object{"name": status, "statusCategory": Object{"name": category}},
		"issuetype": Object{"name": "Task"}, "priority": Object{"name": "Medium"}, "assignee": nil,
		"reporter": Object{"displayName": "Ben"}, "project": Object{"key": strings.SplitN(key, "-", 2)[0]},
		"labels": []any{"linux"}, "created": "2026-09-20T09:00:00.000+0000", "updated": "2026-09-25T09:00:00.000+0000",
	}
	if assigned {
		found["assignee"] = Object{"displayName": "Ana", "accountId": "acc1"}
	}
	return Object{"id": strconv.Itoa(10000 + number), "key": key, "fields": found}
}

// PageRecord is a page as Confluence returns it.
func PageRecord(id, title, spaceID string) Object {
	return Object{"id": id, "title": title, "spaceId": spaceID, "status": "current",
		"version": Object{"number": 3, "createdAt": "2026-09-24T10:00:00.000Z"},
		"_links":  Object{"webui": "/spaces/OPS/pages/" + id + "/" + strings.ReplaceAll(title, " ", "+")}}
}

// Fake is Jira and Confluence for one site, a few records of each.
type Fake struct {
	mu          sync.Mutex
	Issues      []Object
	Description string
	Spaces      []Object
	Pages       []Object
	Body        string
	// People are those who can be given each project's issues.
	People map[string][]Object
	// Comments are each issue's comments, as documents, served PageSize at a time.
	Comments map[string][]Object
	PageSize int
	// Moved maps a key an issue once had to the one it has now.
	Moved map[string]string
	// Refuse maps an issue's key to the reply a change to it gets instead.
	Refuse map[string]httpfake.Reply
	// Sent is each change asked for, in order.
	Sent []Change
}

// New is a site with five issues, two spaces and three pages.
func New() *Fake {
	fake := &Fake{
		People:      map[string][]Object{"OPS": {Ana, Ben, Bea, Cal}, "SEC": {Ana}},
		Comments:    map[string][]Object{"OPS-1": {Document("Seen it")}},
		PageSize:    2,
		Moved:       map[string]string{"OLD-1": "OPS-1"},
		Refuse:      map[string]httpfake.Reply{},
		Description: "<p>Patch <strong>web01</strong> tonight.</p><ul><li>drain</li></ul>",
		Spaces: []Object{
			{"id": "1", "key": "OPS", "name": "Operations", "type": "global", "status": "current", "_links": Object{"webui": "/spaces/OPS"}},
			{"id": "2", "key": "~acc1", "name": "Ana", "type": "personal", "status": "current", "_links": Object{"webui": "/spaces/~acc1"}},
		},
		Pages: []Object{PageRecord("101", "Runbook", "1"), PageRecord("102", "On-call", "1"), PageRecord("201", "Notes", "2")},
		Body:  "<h2>Restart</h2><p>Run <code>systemctl restart app</code>.</p>",
	}
	for number := 1; number <= 5; number++ {
		fake.Issues = append(fake.Issues, IssueRecord(fmt.Sprintf("OPS-%d", number), fmt.Sprintf("Patch web0%d", number), "To Do", "To Do", true))
	}
	fake.Issues[1] = IssueRecord("OPS-2", "Rotate keys", "In Progress", "In Progress", false)
	return fake
}

// Handler answers one request.
func (f *Fake) Handler(request *http.Request) httpfake.Reply {
	f.mu.Lock()
	defer f.mu.Unlock()
	expected := "Basic " + base64.StdEncoding.EncodeToString([]byte(Email+":"+Token))
	if request.Header.Get("Authorization") != expected {
		return httpfake.Status(401, Object{"errorMessages": []any{"Client must be authenticated to access this resource."}})
	}
	query := map[string]string{}
	for key, values := range request.URL.Query() {
		query[key] = values[0]
	}
	path := request.URL.Path
	if rest, ok := strings.CutPrefix(path, "/rest/api/3"); ok {
		return f.jira(rest, query, request)
	}
	if rest, ok := strings.CutPrefix(path, "/wiki"); ok {
		return f.confluence(rest, query)
	}
	return httpfake.Status(404, Object{"errorMessages": []any{"unexpected Atlassian request " + path}})
}

func (f *Fake) jira(path string, query map[string]string, request *http.Request) httpfake.Reply {
	if request.Method != http.MethodGet {
		return f.change(request, path)
	}
	switch {
	case path == "/myself":
		return httpfake.JSON(Object{"accountId": "acc1", "displayName": "Ana", "emailAddress": Email, "active": true, "timeZone": "Europe/London"})
	case path == "/search/jql":
		return f.search(query)
	case strings.HasPrefix(path, "/issue/"):
		key, rest, _ := strings.Cut(strings.TrimPrefix(path, "/issue/"), "/")
		found := f.issue(key)
		if found == nil {
			return notThere()
		}
		return f.about(found, rest, query)
	case path == "/user/assignable/search":
		return f.assignable(query)
	case path == "/project/search":
		start, _ := strconv.Atoi(query["startAt"])
		projects := []Object{
			{"id": "1", "key": "OPS", "name": "Operations", "projectTypeKey": "software"},
			{"id": "2", "key": "SEC", "name": "Security", "projectTypeKey": "business"},
		}
		// One a page, to be paged through.
		return httpfake.JSON(Object{"values": projects[start : start+1], "isLast": start+1 >= len(projects), "startAt": start})
	}
	return httpfake.Status(404, Object{"errorMessages": []any{"unexpected Jira path " + path}})
}

// issue is the issue with this key, or that had it before it moved; nil for none.
func (f *Fake) issue(key string) Object {
	if now, moved := f.Moved[key]; moved {
		key = now
	}
	for _, issue := range f.Issues {
		if issue["key"] == key {
			return issue
		}
	}
	return nil
}

// about is one issue, its comments a page at a time, or the moves it can make.
func (f *Fake) about(found Object, rest string, query map[string]string) httpfake.Reply {
	key, _ := found["key"].(string)
	switch rest {
	case "":
		if !strings.Contains(query["expand"], "renderedFields") {
			return httpfake.JSON(found)
		}
		rendered := Object{"renderedFields": Object{"description": f.Description}}
		for name, value := range found {
			rendered[name] = value
		}
		return httpfake.JSON(rendered)
	case "comment":
		said := f.Comments[key]
		start, _ := strconv.Atoi(query["startAt"])
		size, err := strconv.Atoi(query["maxResults"])
		if err != nil {
			size = 100
		}
		size = min(size, f.PageSize)
		chunk := []Object{}
		for number := min(start, len(said)); number < min(start+size, len(said)); number++ {
			chunk = append(chunk, Object{"id": strconv.Itoa(number), "body": said[number]})
		}
		return httpfake.JSON(Object{"comments": chunk, "startAt": start, "maxResults": size, "total": len(said)})
	case "transitions":
		moves := []Object{}
		for _, one := range workflow[status(found)] {
			about := Object{"id": one.id, "name": one.name, "to": Object{"name": one.to}, "isAvailable": true}
			if query["expand"] == "transitions.fields" {
				about["fields"] = Object{}
				if screen, has := needs[one.id]; has {
					about["fields"] = screen
				}
			}
			moves = append(moves, about)
		}
		return httpfake.JSON(Object{"transitions": moves})
	}
	return httpfake.Status(404, Object{"errorMessages": []any{"unexpected Jira path /issue/" + key + "/" + rest}})
}

// assignable is the people of a project whose name or email starts with the query.
func (f *Fake) assignable(query map[string]string) httpfake.Reply {
	people, known := f.People[query["project"]]
	if !known {
		return httpfake.Status(404, Object{"errorMessages": []any{"No project could be found with that key."}})
	}
	start := strings.ToLower(query["query"])
	found := []Object{}
	for _, person := range people {
		name, _ := person["displayName"].(string)
		email, _ := person["emailAddress"].(string)
		if strings.HasPrefix(strings.ToLower(name), start) || strings.HasPrefix(strings.ToLower(email), start) {
			found = append(found, person)
		}
	}
	return httpfake.JSON(found)
}

// change is a change to an issue, made as Jira makes it, or refused as Refuse says.
func (f *Fake) change(request *http.Request, path string) httpfake.Reply {
	var body Object
	if request.Body != nil {
		sent, _ := io.ReadAll(request.Body)
		_ = json.Unmarshal(sent, &body)
	}
	f.Sent = append(f.Sent, Change{Method: request.Method, Path: path, Body: body})
	key, rest, _ := strings.Cut(strings.TrimPrefix(path, "/issue/"), "/")
	var found Object
	if strings.HasPrefix(path, "/issue/") {
		found = f.issue(key)
	}
	if found == nil {
		return notThere()
	}
	if refusal, refused := f.Refuse[found["key"].(string)]; refused {
		return refusal
	}
	about := found["fields"].(Object)
	switch request.Method + " " + rest {
	case "PUT assignee":
		return f.assign(about, body["accountId"])
	case "PUT ":
		return relabel(about, body)
	case "POST transitions":
		return transition(found, body)
	case "POST comment":
		key := found["key"].(string)
		said, _ := body["body"].(Object)
		f.Comments[key] = append(f.Comments[key], said)
		return httpfake.Status(201, Object{"id": "9", "body": said})
	}
	return httpfake.Status(404, Object{"errorMessages": []any{"unexpected Jira change " + request.Method + " " + path}})
}

// assign gives an issue to the account named, or to nobody for null.
func (f *Fake) assign(about Object, account any) httpfake.Reply {
	if account == nil {
		about["assignee"] = nil
		return httpfake.Reply{Status: 204}
	}
	for _, person := range f.People["OPS"] {
		if person["accountId"] == account {
			about["assignee"] = person
			return httpfake.Reply{Status: 204}
		}
	}
	return httpfake.Status(400, Object{"errorMessages": []any{}, "errors": Object{"assignee": "User does not exist."}})
}

// relabel adds and removes labels, each operation on its own.
func relabel(about Object, body Object) httpfake.Reply {
	labels, _ := about["labels"].([]any)
	update, _ := body["update"].(Object)
	operations, _ := update["labels"].([]any)
	for _, item := range operations {
		operation, _ := item.(Object)
		if added, adds := operation["add"]; adds {
			labels = append(slices.Clone(labels), added)
			continue
		}
		labels = slices.DeleteFunc(slices.Clone(labels), func(label any) bool { return label == operation["remove"] })
	}
	about["labels"] = labels
	return httpfake.Reply{Status: 204}
}

// transition moves an issue by the transition named, when its status allows it and its
// screen needs nothing.
func transition(found Object, body Object) httpfake.Reply {
	asked, _ := body["transition"].(Object)
	wanted, _ := asked["id"].(string)
	for _, one := range workflow[status(found)] {
		if one.id != wanted {
			continue
		}
		if _, asks := needs[wanted]; asks {
			return httpfake.Status(400, Object{"errorMessages": []any{}, "errors": Object{"reason": "Reason is required."}})
		}
		found["fields"].(Object)["status"] = Object{"name": one.to, "statusCategory": Object{"name": one.to}}
		return httpfake.Reply{Status: 204}
	}
	return httpfake.Status(400, Object{"errorMessages": []any{"Transition id is not valid for this issue."}})
}

// status is the name of the status an issue is in.
func status(found Object) string {
	about, _ := found["fields"].(Object)
	where, _ := about["status"].(Object)
	name, _ := where["name"].(string)
	return name
}

func (f *Fake) search(query map[string]string) httpfake.Reply {
	if strings.HasPrefix(strings.ToLower(query["jql"]), "order by") {
		return httpfake.Status(400, Object{"errorMessages": []any{"Unbounded JQL queries are not allowed here."}})
	}
	start, _ := strconv.Atoi(query["nextPageToken"])
	size, err := strconv.Atoi(query["maxResults"])
	if err != nil {
		size = 50
	}
	end := min(start+size, len(f.Issues))
	body := Object{"issues": f.Issues[start:end], "isLast": start+size >= len(f.Issues)}
	if start+size < len(f.Issues) {
		body["nextPageToken"] = strconv.Itoa(start + size)
	}
	return httpfake.JSON(body)
}

func (f *Fake) confluence(path string, query map[string]string) httpfake.Reply {
	switch {
	case path == "/api/v2/spaces":
		if key, ok := query["keys"]; ok {
			found := []Object{}
			for _, space := range f.Spaces {
				if space["key"] == key {
					found = append(found, space)
				}
			}
			return httpfake.JSON(Object{"results": found})
		}
		if query["cursor"] == "2" {
			return httpfake.JSON(Object{"results": f.Spaces[1:], "_links": Object{}})
		}
		return httpfake.JSON(Object{"results": f.Spaces[:1], "_links": Object{"next": "/wiki/api/v2/spaces?cursor=2"}})
	case strings.HasPrefix(path, "/api/v2/spaces/") && strings.HasSuffix(path, "/pages"):
		space := strings.Split(path, "/")[4]
		var inSpace []Object
		for _, page := range f.Pages {
			if page["spaceId"] == space {
				inSpace = append(inSpace, page)
			}
		}
		return httpfake.JSON(Object{"results": titled(inSpace, query)})
	case path == "/api/v2/pages":
		return httpfake.JSON(Object{"results": titled(f.Pages, query)})
	case strings.HasPrefix(path, "/api/v2/pages/"):
		return f.page(strings.TrimPrefix(path, "/api/v2/pages/"))
	case path == "/rest/api/search":
		hit := Object{"content": Object{"id": "101", "type": "page", "title": "Runbook"}, "title": "Runbook",
			"url": "/spaces/OPS/pages/101/Runbook", "resultGlobalContainer": Object{"title": "Operations"},
			"lastModified": "2026-09-24T10:00:00.000Z", "excerpt": "restart the\n app"}
		return httpfake.JSON(Object{"results": []Object{hit}, "_links": Object{}})
	}
	return httpfake.Status(404, Object{"errors": []any{Object{"title": "Not Found", "detail": "unexpected Confluence path " + path}}})
}

func (f *Fake) page(id string) httpfake.Reply {
	for _, page := range f.Pages {
		if page["id"] == id {
			found := Object{"body": Object{"storage": Object{"representation": "storage", "value": f.Body}}}
			for name, value := range page {
				found[name] = value
			}
			return httpfake.JSON(found)
		}
	}
	return httpfake.Status(404, Object{"errors": []any{Object{"status": 404, "title": "Not Found", "detail": "no such page"}}})
}

func titled(pages []Object, query map[string]string) []Object {
	title, wanted := query["title"]
	found := []Object{}
	for _, page := range pages {
		if !wanted || page["title"] == title {
			found = append(found, page)
		}
	}
	return found
}
