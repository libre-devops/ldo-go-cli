// Package jira is Jira Cloud: search issues with JQL, read one (its description as
// Markdown), list projects, and change an issue (who has it, where it stands, its labels,
// a comment), as the account whose API token the profile names. It works through the REST
// API (v3), and needs nothing past the token: it reads, and changes, what its account may
// in Jira's own permissions.
//
// What a comment would change, then the change itself: nothing is sent before then.
//
//	plans, err := jira.Read(ctx, client, []string{"OPS-12"}, jira.Asked{Comment: &text})
//	outcomes, stopped, err := jira.CarryOut(ctx, client, plans, true, changes.MaxChanges)
package jira

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/libre-devops/ldo-go-cli/internal/atlassian"
	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/core/fields"
	"github.com/libre-devops/ldo-go-cli/internal/core/httpx"
	"github.com/libre-devops/ldo-go-cli/internal/core/keychain"
	"github.com/libre-devops/ldo-go-cli/internal/core/markdown"
	"github.com/libre-devops/ldo-go-cli/internal/core/util"
	"github.com/libre-devops/ldo-go-cli/internal/core/yamltext"
)

// DefaultJQL is the issues not done: Jira refuses a query with no restriction at all, so
// none is ever sent without one.
const DefaultJQL = "statusCategory != Done ORDER BY updated DESC"

// Fields are the fields a search asks for.
const Fields = "summary,status,issuetype,priority,assignee,reporter,created,updated,labels,project"

// pageSize is the most Jira gives in one page of a search, or of an issue's comments.
const pageSize = 100

// peoplePage is the most people one search for an assignee gives.
const peoplePage = 50

// issuePath is where an issue is, before its key.
const issuePath = "/rest/api/3/issue"

// WriteHint is what to say when a change is refused.
const WriteHint = "changing an issue takes the project's own permission for it (Add Comments, Assign " +
	"Issues, Transition Issues or Edit Issues): ask whoever administers the project"

var (
	issueKey   = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]*-[1-9][0-9]*$`)
	projectKey = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]*$`)
)

// send is how one change is sent: the method, what follows the issue in the path, and
// whether sending it twice does it once.
type send struct {
	method string
	rest   string
	again  bool
}

// sends is how each change is sent. A comment sent twice is there twice, and a transition
// taken twice may move the issue on again, so neither is sent again on a timeout or a
// 5xx: a second run makes the change if it is not made by then.
var sends = map[string]send{
	"assignee": {http.MethodPut, "/assignee", true},
	"labels":   {http.MethodPut, "", true},
	"status":   {http.MethodPost, "/transitions", false},
	"comment":  {http.MethodPost, "/comment", false},
}

// Issue is one Jira issue: its key, what it is, where it stands, and who has it.
type Issue struct {
	Key     string
	ID      string
	Summary string
	Type    string
	Status  string
	// StatusCategory is To Do, In Progress or Done, as Jira groups every status.
	StatusCategory string
	Priority       string
	Assignee       string
	Reporter       string
	Project        string
	Labels         []string
	Created        time.Time
	Updated        time.Time
	URL            string
	// Description is Markdown, when the issue was read on its own.
	Description string
	// AssigneeID is the account id of whoever has it; empty for nobody.
	AssigneeID string
	Raw        httpx.Object
}

// IssueFrom is an issue from Jira's JSON; site makes its link.
func IssueFrom(data httpx.Object, site, description string) Issue {
	found := fields.Map(data["fields"])
	status := fields.Map(found["status"])
	assignee := fields.Map(found["assignee"])
	key := fields.Text(data, "key")
	return Issue{
		Key: key, ID: fields.Text(data, "id"), Summary: fields.Text(found, "summary"),
		Type: fields.Text(fields.Map(found["issuetype"]), "name"), Status: fields.Text(status, "name"),
		StatusCategory: fields.Text(fields.Map(status["statusCategory"]), "name"),
		Priority:       fields.Text(fields.Map(found["priority"]), "name"),
		Assignee:       fields.Text(assignee, "displayName"),
		Reporter:       fields.Text(fields.Map(found["reporter"]), "displayName"),
		Project:        fields.Text(fields.Map(found["project"]), "key"),
		Labels:         fields.Strings(found["labels"]), Created: fields.When(found, "created"), Updated: fields.When(found, "updated"),
		URL: site + "/browse/" + key, Description: description, AssigneeID: fields.Text(assignee, "accountId"), Raw: data,
	}
}

// Project is one Jira project.
type Project struct {
	Key  string
	ID   string
	Name string
	Type string
	URL  string
}

// ProjectFrom is a project from Jira's JSON; site makes its link.
func ProjectFrom(data httpx.Object, site string) Project {
	key := fields.Text(data, "key")
	return Project{Key: key, ID: fields.Text(data, "id"), Name: fields.Text(data, "name"), Type: fields.Text(data, "projectTypeKey"),
		URL: site + "/browse/" + key}
}

// Person is someone with an Atlassian account: the id Jira knows them by, their name, and
// their email where their privacy settings show it.
type Person struct {
	AccountID string
	Name      string
	Email     string
	// Active is false for someone who has left.
	Active bool
}

// PersonFrom is a person from Jira's JSON: active unless it says they are not.
func PersonFrom(data httpx.Object) Person {
	active, said := fields.Flag(data["active"])
	return Person{AccountID: fields.Text(data, "accountId"), Name: fields.Text(data, "displayName"),
		Email: fields.Text(data, "emailAddress"), Active: !said || active}
}

// Transition is one move an issue can make from where it stands: its id and name, the
// status it leads to, and the fields its screen will not go without (those it requires
// that have no default).
type Transition struct {
	ID    string
	Name  string
	To    string
	Needs []string
}

// TransitionFrom is a transition from Jira's JSON, read with its screen's fields. It is
// read with its keys in the order Jira sent them, which a map does not keep: the fields
// it needs are named in that order.
func TransitionFrom(data yamltext.Ordered) Transition {
	var needs []string
	for _, field := range within(data, "fields") {
		described, _ := field.Value.(yamltext.Ordered)
		if held(described, "required") == true && held(described, "hasDefaultValue") != true {
			needs = append(needs, or(textOf(described, "name"), field.Key))
		}
	}
	return Transition{ID: textOf(data, "id"), Name: textOf(data, "name"), To: textOf(within(data, "to"), "name"), Needs: needs}
}

// held is what data holds under key, or nil: the last of them when the key was sent
// twice, as JSON read into a map has it.
func held(data yamltext.Ordered, key string) any {
	var found any
	for _, pair := range data {
		if pair.Key == key {
			found = pair.Value
		}
	}
	return found
}

// within is the object data holds under key, or an empty one, each of its keys once: in
// the place it was first sent, with the value it was last sent with.
func within(data yamltext.Ordered, key string) yamltext.Ordered {
	found, _ := held(data, key).(yamltext.Ordered)
	once := yamltext.Ordered{}
	for _, pair := range found {
		once = once.Set(pair.Key, pair.Value)
	}
	return once
}

// textOf is what data holds under key as text, as fields.Text reads it from a map.
func textOf(data yamltext.Ordered, key string) string {
	return fields.String(held(data, key))
}

// or is text, or fallback when there is none.
func or(text, fallback string) string {
	if text != "" {
		return text
	}
	return fallback
}

// Client reads one site's Jira as one account, and changes an issue when given a plan to.
type Client struct {
	API *httpx.Client
}

// New is a Jira client for the profile's site.
func New(profile atlassian.Profile, secrets keychain.Source, client *http.Client) (*Client, error) {
	api, err := atlassian.NewClient("Jira", profile, secrets, client)
	if err != nil {
		return nil, err
	}
	return &Client{API: api}, nil
}

// Site is the site's address, for links.
func (c *Client) Site() string { return c.API.BaseURL() }

// Whoami is the account the token belongs to, as Jira has it.
func (c *Client) Whoami(ctx context.Context) (httpx.Object, error) {
	return c.API.Get(ctx, "/rest/api/3/myself", nil)
}

// Issues are the issues jql finds, in its order, up to limit.
func (c *Client) Issues(ctx context.Context, jql string, limit int) ([]Issue, error) {
	if limit < 1 {
		return nil, errs.Inputf("limit must be at least 1")
	}
	found := []Issue{}
	token := ""
	for len(found) < limit {
		params := url.Values{"jql": {jql}, "fields": {Fields}, "maxResults": {strconv.Itoa(min(pageSize, limit-len(found)))}}
		if token != "" {
			params.Set("nextPageToken", token)
		}
		page, err := c.API.Get(ctx, "/rest/api/3/search/jql", params)
		if err != nil {
			return nil, err
		}
		for _, item := range fields.Objects(page["issues"]) {
			found = append(found, IssueFrom(item, c.Site(), ""))
		}
		token = fields.String(page["nextPageToken"])
		if last, ok := page["isLast"].(bool); !ok || last || token == "" {
			break
		}
	}
	return found[:min(limit, len(found))], nil
}

// Me is whoever the token is for: who "me" is, for giving them an issue.
func (c *Client) Me(ctx context.Context) (Person, error) {
	data, err := c.Whoami(ctx)
	if err != nil {
		return Person{}, err
	}
	return PersonFrom(data), nil
}

// Issue is one issue, with its description as Markdown.
func (c *Client) Issue(ctx context.Context, key string) (Issue, error) {
	wanted, err := keyOf(key)
	if err != nil {
		return Issue{}, err
	}
	data, err := c.API.Get(ctx, issuePath+"/"+wanted, url.Values{"fields": {Fields + ",description"}, "expand": {"renderedFields"}})
	if err != nil {
		return Issue{}, err
	}
	description := ""
	if html := fields.Text(fields.Map(data["renderedFields"]), "description"); html != "" {
		description = strings.TrimSpace(markdown.FromHTML(html))
	}
	return IssueFrom(data, c.Site(), description), nil
}

// IssueAsItStands is one issue without its description, which planning a change to it
// has no use for.
func (c *Client) IssueAsItStands(ctx context.Context, key string) (Issue, error) {
	wanted, err := keyOf(key)
	if err != nil {
		return Issue{}, err
	}
	data, err := c.API.Get(ctx, issuePath+"/"+wanted, url.Values{"fields": {Fields}})
	if err != nil {
		return Issue{}, err
	}
	return IssueFrom(data, c.Site(), ""), nil
}

// Projects are every project the account can see.
func (c *Client) Projects(ctx context.Context) ([]Project, error) {
	found := []Project{}
	start := 0
	for {
		page, err := c.API.Get(ctx, "/rest/api/3/project/search", url.Values{"startAt": {strconv.Itoa(start)}, "maxResults": {"50"}})
		if err != nil {
			return nil, err
		}
		values := fields.Objects(page["values"])
		for _, item := range values {
			found = append(found, ProjectFrom(item, c.Site()))
		}
		start += len(values)
		if last, ok := page["isLast"].(bool); !ok || last || len(values) == 0 {
			return found, nil
		}
	}
}

// Comments are the text of every comment on an issue, oldest first, each as plain lines
// (atlassian.DocumentText).
func (c *Client) Comments(ctx context.Context, key string) ([]string, error) {
	wanted, err := keyOf(key)
	if err != nil {
		return nil, err
	}
	found := []string{}
	for {
		page, err := c.API.Get(ctx, issuePath+"/"+wanted+"/comment",
			url.Values{"startAt": {strconv.Itoa(len(found))}, "maxResults": {strconv.Itoa(pageSize)}})
		if err != nil {
			return nil, err
		}
		comments := fields.Items(page["comments"])
		for _, comment := range comments {
			found = append(found, atlassian.DocumentText(fields.Map(comment)["body"]))
		}
		total, known := fields.Number(page["total"])
		if len(comments) == 0 || !known || float64(len(found)) >= total {
			return found, nil
		}
	}
}

// Transitions are the moves an issue can make from where it stands, as this account, each
// with the fields its screen will not go without.
func (c *Client) Transitions(ctx context.Context, key string) ([]Transition, error) {
	wanted, err := keyOf(key)
	if err != nil {
		return nil, err
	}
	path := issuePath + "/" + wanted + "/transitions"
	body, err := c.API.GetText(ctx, path, url.Values{"expand": {"transitions.fields"}})
	if err != nil {
		return nil, err
	}
	// Read with each object's keys in the order Jira sent them, for TransitionFrom.
	decoded, err := yamltext.Decode([]byte(body), false)
	if err != nil {
		return nil, errs.APIf("%s: GET %s did not return JSON", c.API.Name(), path)
	}
	page, ok := decoded.(yamltext.Ordered)
	if !ok {
		return nil, errs.APIf("%s: GET %s did not return a JSON object", c.API.Name(), path)
	}
	found := []Transition{}
	for _, item := range fields.Items(held(page, "transitions")) {
		// Something that is not an object is read as an empty one, as every model reads.
		move, _ := item.(yamltext.Ordered)
		if held(move, "isAvailable") == false {
			continue
		}
		found = append(found, TransitionFrom(move))
	}
	return found, nil
}

// Assignable are the people query finds who can be given project's issues: those whose
// name or email starts with it. An email hidden by its owner's privacy settings may not
// be found by.
func (c *Client) Assignable(ctx context.Context, project, query string) ([]Person, error) {
	if !projectKey.MatchString(project) {
		return nil, errs.Inputf("%s is not a project key", util.PythonRepr(project))
	}
	wanted := util.PythonStrip(query)
	if wanted == "" || control.MatchString(wanted) {
		return nil, errs.Inputf("a person is found by one line of text: a name or an email")
	}
	found, err := c.API.GetList(ctx, "/rest/api/3/user/assignable/search",
		url.Values{"project": {project}, "query": {wanted}, "maxResults": {strconv.Itoa(peoplePage)}})
	if err != nil {
		return nil, err
	}
	people := make([]Person, len(found))
	for index, item := range found {
		people[index] = PersonFrom(fields.Map(item))
	}
	return people, nil
}

// Change makes the changes planned holds (see PlanFor), a request for each, in its order.
// Nothing is sent for a plan with no changes.
func (c *Client) Change(ctx context.Context, planned Plan) error {
	wanted, err := keyOf(planned.Issue.Key)
	if err != nil {
		return err
	}
	for _, step := range planned.Steps {
		how, known := sends[step.Field]
		if !known {
			// A library caller's own mistake: a step is one of the four PlanFor makes.
			return fmt.Errorf("nothing sends a change to %q", step.Field)
		}
		_, err := c.API.Do(ctx, how.method, issuePath+"/"+wanted+how.rest, httpx.Call{JSON: step.Body, AllowEmpty: true, Once: !how.again})
		if err != nil {
			return explained(err)
		}
	}
	return nil
}

// keyOf is an issue's key, once it is one: it goes into the path.
func keyOf(key string) (string, error) {
	wanted := strings.ToUpper(util.PythonStrip(key))
	if !issueKey.MatchString(wanted) {
		return "", errs.Inputf("%s is not an issue key", util.PythonRepr(key)).WithHint("e.g. OPS-123")
	}
	return wanted, nil
}

// explained is a change that was refused, saying what changing an issue takes.
func explained(err error) error {
	refused := errs.As(err)
	if refused == nil || refused.Kind != errs.API || refused.Status != http.StatusForbidden {
		return err
	}
	told := *refused
	told.Hint = WriteHint
	return &told
}
