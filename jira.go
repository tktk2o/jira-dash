package main

import (
	"context"

	jirapkg "jira-dash/internal/jira"
	"jira-dash/internal/preset"
)

// Issue, Sprint, Comment and JiraTime live in internal/jira: the CLI and the
// TUI both need the exact same JSON shape, and a duplicate type is how that
// shape drifts silently. Aliased rather than renamed at every call site so
// this move's diff does not bury the two behavioural changes (Task 2) under
// hundreds of mechanical ones.
type Issue = jirapkg.Issue
type Sprint = jirapkg.Sprint
type Comment = jirapkg.Comment
type JiraTime = jirapkg.JiraTime
type Transition = jirapkg.Transition
type User = jirapkg.User

// Searcher is the only door to the outside world. Keeping it one interface
// means the whole UI is testable without a network, and that the CLI can be
// swapped for direct REST calls later without touching the model.
//
// Create is the one write in the whole program. It is on this interface rather
// than routed through a user-configured command because the summary has to be
// typed into the dashboard, and a config command cannot ask for input.
//
// Transitions and AssignableUsers back the two choicesFrom sources that need a
// live call (choicesFromTransitions / choicesFromAssignees in config.go) -
// choicesFrom: statuses needs neither, since it is derived from rows jhd
// already holds.
type Searcher interface {
	Search(ctx context.Context, jql string, limit int) ([]Issue, error)
	Issue(ctx context.Context, key string) (string, error)
	Comments(ctx context.Context, key string) ([]Comment, error)
	// Create returns warnings beside the issue: steps after the create (extra
	// fields, the status move) that failed while the issue itself exists.
	Create(ctx context.Context, req NewIssueRequest) (Issue, []string, error)
	Transitions(ctx context.Context, key string) ([]Transition, error)
	AssignableUsers(ctx context.Context, issueKey, query string) ([]User, error)
	// BulkIssues prefetches descriptions for many issues in one round trip -
	// the model uses it right after a section fetch lands, so opening the
	// preview on one of those rows usually needs no further call at all.
	BulkIssues(ctx context.Context, keys []string) (map[string]string, error)
	// NearRateLimit reports whether the last response this Searcher made was
	// close enough to Jira's rate limit that the auto-refetch tick should
	// skip this lap rather than spend a call on a background refresh nobody
	// is waiting on.
	NearRateLimit() bool
}

// NewIssueRequest is everything the create prompt collects. Project and sprint
// are not typed by hand: they are read off the row the cursor was on, which is
// what makes a new issue land beside the ones you were looking at.
type NewIssueRequest struct {
	Project string
	Type    string
	Summary string
	// Sprint is a name, not the row's Sprint.ID, because
	// internal/jira.NewIssue only resolves sprints by name (create.go's
	// ActiveSprint, matching the old CLI's --sprint flag). That reopens the
	// exact ambiguity Sprint.ID exists to avoid - two boards can share a
	// sprint name - but there is no id-based path into Client.Create to
	// route around it without extending internal/jira, which is a different
	// task.
	Sprint string
	// Parent makes the new issue a subtask of this key instead of a
	// top-level issue. When set, the create prompt leaves Sprint empty: a
	// subtask inherits its parent's sprint, and Jira rejects setting one
	// explicitly on many configurations.
	Parent string
	// Board scopes Sprint to the board with this name; set only by a preset.
	Board string
	// After is what a preset asks for once the issue exists. A pointer so a
	// request without a preset stays comparable.
	After *AfterCreate
}

// AfterCreate is the follow-up work a preset adds to a create: the fields
// Create has no slot for, and the status to move to.
type AfterCreate struct {
	Fields preset.Fields
	Status string
}

// commentsMax mirrors cmd/jira's own default (comment_cmd.go's
// -m/--max-results): the preview pane has no flag to ask for more, so it
// gets the same ceiling the compat CLI defaults to.
const commentsMax = 50

// Adapter satisfies Searcher on top of *internal/jira.Client. Searcher
// speaks in the TUI's vocabulary - Issue returns rendered Markdown for the
// preview pane - while Client speaks in the API's, returning a struct.
// Bending Client to the one caller that wants prose would tie the API layer
// to this program's UI, so the mapping lives here instead.
type Adapter struct {
	Client *jirapkg.Client
}

// Search runs a section's JQL.
func (a Adapter) Search(ctx context.Context, jql string, limit int) ([]Issue, error) {
	return a.Client.Search(ctx, jql, limit)
}

// Issue returns the body of the preview: the description, and nothing else.
// The header already states the type, status, project, assignee, reporter and
// priority, so the preview would otherwise print every one of them twice.
func (a Adapter) Issue(ctx context.Context, key string) (string, error) {
	return a.Client.IssueDescription(ctx, key)
}

// Comments reads an issue's thread.
func (a Adapter) Comments(ctx context.Context, key string) ([]Comment, error) {
	return a.Client.Comments(ctx, key, commentsMax)
}

// Create files a new issue. It is the one call in this program that writes.
func (a Adapter) Create(ctx context.Context, req NewIssueRequest) (Issue, []string, error) {
	issue, err := a.Client.Create(ctx, jirapkg.NewIssue{
		ProjectKey: req.Project,
		Type:       req.Type,
		Summary:    req.Summary,
		Sprint:     req.Sprint,
		Board:      req.Board,
		Parent:     req.Parent,
	})
	if err != nil || req.After == nil {
		return issue, nil, err
	}

	// Past this point the issue exists, so a failure is a warning, never an
	// error: failing the whole call would read as "nothing was created".
	var warnings []string
	if edit, ok := preset.ToEdit(req.After.Fields); ok {
		if err := a.Client.Edit(ctx, issue.Key, edit); err != nil {
			warnings = append(warnings, "fields not applied: "+err.Error())
		}
	}
	if req.After.Status != "" {
		if err := a.Client.Transition(ctx, issue.Key, req.After.Status); err != nil {
			warnings = append(warnings, "not moved to "+req.After.Status+": "+err.Error())
		}
	}
	return issue, warnings, nil
}

// Transitions lists the status changes key can make right now, for the
// choicesFrom: transitions picker.
func (a Adapter) Transitions(ctx context.Context, key string) ([]Transition, error) {
	return a.Client.Transitions(ctx, key)
}

// AssignableUsers lists the accounts issueKey can be assigned to, for the
// choicesFrom: assignees picker. The picker has no text field to type a query
// into, so the model always calls this with an empty one - kept on the
// interface anyway so Adapter matches Client's own shape exactly.
func (a Adapter) AssignableUsers(ctx context.Context, issueKey, query string) ([]User, error) {
	return a.Client.AssignableUsers(ctx, issueKey, query)
}

// BulkIssues prefetches many descriptions in one round trip.
func (a Adapter) BulkIssues(ctx context.Context, keys []string) (map[string]string, error) {
	return a.Client.BulkIssues(ctx, keys)
}

// NearRateLimit reports whether the client's most recent response was close
// to Jira's rate limit.
func (a Adapter) NearRateLimit() bool {
	return a.Client.NearRateLimit()
}
