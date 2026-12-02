package jira

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
)

// NewIssue is what `jira create` needs to open one issue. Sprint is a name,
// not an id - the CLI's `--sprint` flag has always taken a name, and
// resolving it to an id is ActiveSprint's job, not the caller's.
type NewIssue struct {
	ProjectKey  string
	Type        string
	Summary     string
	Description string
	Sprint      string
	// Board scopes Sprint to the board with this name. Empty means every board
	// of the project, which is what a bare --sprint has always meant.
	Board string
	// Parent makes this issue a subtask of the named key. Sent as the
	// "parent" field the same way edit.go's Parent does, since the create
	// and edit endpoints take the same shape for it.
	Parent string
	// Extra holds raw fields (--fields-json) merged into POST /issue. A key the
	// typed fields above also set loses to them, so a flag never gets silently
	// overridden by a stray JSON key.
	Extra map[string]any
}

// rawProjectRef is the shape POST /issue expects to identify the project: a
// key, nothing else. Distinct from rawProject (issue.go's read-side shape,
// which also carries a name Jira never asks for on write).
type rawProjectRef struct {
	Key string `json:"key"`
}

type createRequest struct {
	Fields map[string]any `json:"fields"`
}

type createResponse struct {
	Key string `json:"key"`
}

// Create opens a new issue and returns it re-fetched through Issue, so the
// caller gets back the same shape `jira search`/`jira get` promise rather
// than the bare key POST /issue itself returns.
func (c *Client) Create(ctx context.Context, n NewIssue) (Issue, error) {
	fieldIDs, err := c.FieldIDs(ctx)
	if err != nil {
		return Issue{}, err
	}

	fields := map[string]any{}
	for k, v := range n.Extra {
		fields[k] = v
	}
	for k, v := range map[string]any{
		"project":   rawProjectRef{Key: n.ProjectKey},
		"issuetype": rawNamed{Name: n.Type},
		"summary":   n.Summary,
	} {
		fields[k] = v
	}
	if n.Description != "" {
		doc := markdownToADF(n.Description)
		fields["description"] = doc
	}
	if n.Parent != "" {
		fields["parent"] = rawIssueRef{Key: n.Parent}
	}

	if n.Sprint != "" {
		sprint, err := c.resolveSprint(ctx, n)
		if err != nil {
			return Issue{}, err
		}
		if fieldIDs.Sprint == "" {
			// Silently dropping this would file the issue into the backlog
			// with no sprint set, which looks like Jira ignored the flag
			// rather than like this site simply has no Sprint field.
			return Issue{}, fmt.Errorf("this site has no Sprint field configured; cannot set --sprint %q", n.Sprint)
		}
		fields[fieldIDs.Sprint] = sprint.ID
	}

	var resp createResponse
	if err := c.do(ctx, http.MethodPost, "/issue", createRequest{Fields: fields}, &resp); err != nil {
		return Issue{}, err
	}
	return c.Issue(ctx, resp.Key)
}

// rawBoard is one element of GET /board's `values` array.
type rawBoard struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
}

// boardsResponse is one page of GET /board. IsLast is the agile API's own
// signal that there is no next page - startAt/maxResults alone would leave
// callers guessing whether a short page meant "done" or "coincidentally
// exactly maxResults short of the truth".
type boardsResponse struct {
	Values []rawBoard `json:"values"`
	IsLast bool       `json:"isLast"`
}

// sprintsResponse is one page of GET /board/{id}/sprint, paginated the same
// way boardsResponse is.
type sprintsResponse struct {
	Values []Sprint `json:"values"`
	IsLast bool     `json:"isLast"`
}

// maxActiveSprintPages caps how many pages ActiveSprint will fetch per
// board/sprint listing. A real site's boards or sprints number in the tens
// to low hundreds; this cap exists so a site that never returns isLast=true
// (a misbehaving proxy, say) makes ActiveSprint fail loudly instead of
// looping forever.
const maxActiveSprintPages = 50

// pageSize is the maxResults this program asks the agile API for per page.
// Large enough that most sites finish in one round trip, without being so
// large a single response becomes unwieldy.
const pageSize = 50

// ActiveSprint resolves a sprint name to the Sprint a new issue should join:
// the board's active sprint if its name has prefix, otherwise a future one
// with that prefix, and never a closed sprint. This mirrors
// Issue.CurrentSprint's own preference (active over future, closed never) so
// that `jira create --sprint <name>` lands an issue in the same place
// `jira search` would already show it - the two must agree, or an issue
// created here could look misfiled the moment it is searched for.
func (c *Client) ActiveSprint(ctx context.Context, projectKey, prefix string) (Sprint, error) {
	wantedID, byIDErr := strconv.Atoi(prefix)
	boards, err := c.listBoards(ctx, projectKey)
	if err != nil {
		return Sprint{}, err
	}
	if len(boards) == 0 {
		return Sprint{}, fmt.Errorf("no board found for project %q", projectKey)
	}

	var future Sprint
	var haveFuture bool
	for _, board := range boards {
		sprints, err := c.listSprints(ctx, board.ID)
		if err != nil {
			// A kanban board doesn't support sprints at all - Jira answers
			// GET /board/{id}/sprint with a 400 for one, not because
			// anything is wrong, but because the concept doesn't apply.
			// Boards are unordered from Jira's point of view, so a project
			// mixing kanban and scrum boards can list the kanban one
			// first; treating this as "zero sprints on this board" instead
			// of aborting lets ActiveSprint keep walking to the scrum board
			// that actually holds the sprint. Any other status (401, 500,
			// a 400 about something else) still aborts as before.
			var statusErr *httpStatusError
			if errors.As(err, &statusErr) && statusErr.StatusCode() == http.StatusBadRequest {
				continue
			}
			return Sprint{}, err
		}
		for _, s := range sprints {
			matches := prefix == "" || (byIDErr == nil && s.ID == wantedID) ||
				(byIDErr != nil && strings.HasPrefix(s.Name, prefix))
			if !matches {
				continue
			}
			switch s.State {
			case "active":
				return s, nil
			case "future":
				if !haveFuture {
					future, haveFuture = s, true
				}
			}
		}
	}
	if haveFuture {
		return future, nil
	}
	return Sprint{}, fmt.Errorf("no active or future sprint named %q found for project %q", prefix, projectKey)
}

// ActiveSprintSpec asks BoardSprint for the board's single active sprint
// instead of matching a name.
const ActiveSprintSpec = "active"

func (c *Client) resolveSprint(ctx context.Context, n NewIssue) (Sprint, error) {
	if n.Board == "" {
		return c.ActiveSprint(ctx, n.ProjectKey, n.Sprint)
	}
	return c.BoardSprint(ctx, n.ProjectKey, n.Board, n.Sprint)
}

// BoardSprint resolves spec against the board named board. "active" must match
// exactly one active sprint: unlike a name prefix there is nothing to prefer
// between two, and guessing would file the issue into the wrong iteration.
// Anything else is a name prefix or id with ActiveSprint's own preference
// (active over future, never closed).
func (c *Client) BoardSprint(ctx context.Context, projectKey, board, spec string) (Sprint, error) {
	boards, err := c.listBoards(ctx, projectKey)
	if err != nil {
		return Sprint{}, err
	}
	var sprints []Sprint
	var found bool
	for _, b := range boards {
		if b.Name != board {
			continue
		}
		found = true
		got, err := c.listSprints(ctx, b.ID)
		if err != nil {
			// Same kanban-board 400 as ActiveSprint: not a failure, just no sprints.
			var statusErr *httpStatusError
			if errors.As(err, &statusErr) && statusErr.StatusCode() == http.StatusBadRequest {
				continue
			}
			return Sprint{}, err
		}
		for _, sp := range got {
			// Two boards can share a sprint; counting it twice would make a
			// single active sprint look ambiguous.
			if !slices.ContainsFunc(sprints, func(o Sprint) bool { return o.ID == sp.ID }) {
				sprints = append(sprints, sp)
			}
		}
	}
	if !found {
		return Sprint{}, fmt.Errorf("no board named %q found for project %q", board, projectKey)
	}
	return pickBoardSprint(sprints, spec, board)
}

// maxNamedSprints caps how many sprint names an "ambiguous" error lists.
const maxNamedSprints = 5

// pickBoardSprint is BoardSprint's choice with the I/O taken out.
func pickBoardSprint(sprints []Sprint, spec, board string) (Sprint, error) {
	if spec == ActiveSprintSpec {
		var active []Sprint
		for _, s := range sprints {
			if s.State == "active" {
				active = append(active, s)
			}
		}
		switch len(active) {
		case 1:
			return active[0], nil
		case 0:
			return Sprint{}, fmt.Errorf("board %q has no active sprint", board)
		}
		names := make([]string, 0, maxNamedSprints)
		for _, s := range active[:min(len(active), maxNamedSprints)] {
			names = append(names, s.Name)
		}
		return Sprint{}, fmt.Errorf("board %q has %d active sprints (%s); name one with --sprint",
			board, len(active), strings.Join(names, ", "))
	}

	wantedID, byIDErr := strconv.Atoi(spec)
	var future Sprint
	var haveFuture bool
	for _, s := range sprints {
		matches := spec == "" || (byIDErr == nil && s.ID == wantedID) ||
			(byIDErr != nil && strings.HasPrefix(s.Name, spec))
		if !matches {
			continue
		}
		switch s.State {
		case "active":
			return s, nil
		case "future":
			if !haveFuture {
				future, haveFuture = s, true
			}
		}
	}
	if haveFuture {
		return future, nil
	}
	return Sprint{}, fmt.Errorf("no active or future sprint named %q found on board %q", spec, board)
}

// listBoards walks every page of GET /board for a project, stopping at
// isLast (or maxActiveSprintPages, whichever comes first) so a site with
// more boards than fit on one page is not silently truncated to its first
// page - the bug this function exists to fix.
func (c *Client) listBoards(ctx context.Context, projectKey string) ([]rawBoard, error) {
	var boards []rawBoard
	for page := 0; page < maxActiveSprintPages; page++ {
		q := url.Values{
			"projectKeyOrId": {projectKey},
			"startAt":        {strconv.Itoa(page * pageSize)},
			"maxResults":     {strconv.Itoa(pageSize)},
		}
		var resp boardsResponse
		if err := c.doAgile(ctx, http.MethodGet, "/board?"+q.Encode(), nil, &resp); err != nil {
			return nil, err
		}
		boards = append(boards, resp.Values...)
		if resp.IsLast || len(resp.Values) == 0 {
			return boards, nil
		}
	}
	return boards, nil
}

// listSprints walks every page of GET /board/{id}/sprint the same way
// listBoards walks /board, so a board with more active/future sprints than
// fit on one page cannot hide the real active sprint on a later page.
func (c *Client) listSprints(ctx context.Context, boardID int) ([]Sprint, error) {
	var sprints []Sprint
	for page := 0; page < maxActiveSprintPages; page++ {
		q := url.Values{
			"state":      {"active,future"},
			"startAt":    {strconv.Itoa(page * pageSize)},
			"maxResults": {strconv.Itoa(pageSize)},
		}
		var resp sprintsResponse
		path := fmt.Sprintf("/board/%d/sprint?%s", boardID, q.Encode())
		if err := c.doAgile(ctx, http.MethodGet, path, nil, &resp); err != nil {
			return nil, err
		}
		sprints = append(sprints, resp.Values...)
		if resp.IsLast || len(resp.Values) == 0 {
			return sprints, nil
		}
	}
	return sprints, nil
}
