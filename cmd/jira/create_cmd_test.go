package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	jirapkg "jira-dash/internal/jira"
	"jira-dash/internal/preset"
)

func TestCreateAcceptsBothShortAndLongFlags(t *testing.T) {
	fc := &fakeClient{createdIssue: jirapkg.Issue{Key: "ABC-9"}}
	err := runCreate(context.Background(), fc, []string{
		"-p", "ABC", "-t", "Bug", "-s", "Fix the thing", "-d", "It is broken",
	}, &bytes.Buffer{})
	if err != nil {
		t.Fatal(err)
	}
	if fc.lastCreateInput.ProjectKey != "ABC" || fc.lastCreateInput.Type != "Bug" ||
		fc.lastCreateInput.Summary != "Fix the thing" || fc.lastCreateInput.Description != "It is broken" {
		t.Errorf("create input = %+v", fc.lastCreateInput)
	}
}

// --dry-run must not call Create, Edit, or anything else - the whole point
// of the flag is that nothing goes out over the network.
func TestCreateDryRunSendsNothing(t *testing.T) {
	fc := &fakeClient{}
	var buf bytes.Buffer
	err := runCreate(context.Background(), fc, []string{
		"-p", "ABC", "-t", "Bug", "-s", "x", "--assignee", "acc-1", "--dry-run",
	}, &buf)
	if err != nil {
		t.Fatal(err)
	}
	if len(fc.calls) != 0 {
		t.Errorf("client was called during --dry-run: %v", fc.calls)
	}
	if !strings.Contains(buf.String(), "ABC") || !strings.Contains(buf.String(), "assignee") {
		t.Errorf("dry-run output missing expected content: %s", buf.String())
	}
}

// Flags with no field on NewIssue (assignee, priority, labels, ...) are
// applied through a follow-up Edit call, since Edit's pointer fields cover
// almost exactly this same set - see postCreateEdit's own comment on why.
func TestCreateAppliesExtraFieldsThroughAFollowUpEdit(t *testing.T) {
	fc := &fakeClient{createdIssue: jirapkg.Issue{Key: "ABC-9"}, issue: jirapkg.Issue{Key: "ABC-9", Summary: "refreshed"}}
	err := runCreate(context.Background(), fc, []string{
		"-p", "ABC", "-t", "Bug", "-s", "x", "--priority", "High", "--labels", "urgent,backend",
	}, &bytes.Buffer{})
	if err != nil {
		t.Fatal(err)
	}
	if fc.lastEditKey != "ABC-9" {
		t.Errorf("edit key = %q", fc.lastEditKey)
	}
	if fc.lastEditInput.Priority == nil || *fc.lastEditInput.Priority != "High" {
		t.Errorf("edit priority = %v", fc.lastEditInput.Priority)
	}
	if fc.lastEditInput.Labels == nil || *fc.lastEditInput.Labels != "urgent,backend" {
		t.Errorf("edit labels = %v", fc.lastEditInput.Labels)
	}
}

func TestCreateRequiresProjectTypeAndSummary(t *testing.T) {
	fc := &fakeClient{}
	if err := runCreate(context.Background(), fc, []string{"-t", "Bug", "-s", "x"}, &bytes.Buffer{}); err == nil {
		t.Error("want an error with no -p")
	}
	if len(fc.calls) != 0 {
		t.Errorf("client was called despite missing required flags: %v", fc.calls)
	}
}

// --fields-json reaches Create as NewIssue.Extra; it is not a follow-up Edit.
func TestCreatePassesFieldsJSONToCreate(t *testing.T) {
	fc := &fakeClient{createdIssue: jirapkg.Issue{Key: "ABC-9"}}
	err := runCreate(context.Background(), fc, []string{
		"-p", "ABC", "-t", "Bug", "-s", "x", "--fields-json", `{"customfield_10001":"x"}`,
	}, &bytes.Buffer{})
	if err != nil {
		t.Fatal(err)
	}
	if fc.lastCreateInput.Extra["customfield_10001"] != "x" {
		t.Errorf("extra = %v", fc.lastCreateInput.Extra)
	}
}

// A subtask needs its parent in the POST itself; Jira returns 400 otherwise.
func TestCreateSendsParentInCreateNotInFollowUpEdit(t *testing.T) {
	fc := &fakeClient{createdIssue: jirapkg.Issue{Key: "ABC-9"}}
	err := runCreate(context.Background(), fc, []string{
		"-p", "ABC", "-t", "Sub-task", "-s", "x", "-parent", "ABC-1",
	}, &bytes.Buffer{})
	if err != nil {
		t.Fatal(err)
	}
	if fc.lastCreateInput.Parent != "ABC-1" {
		t.Errorf("create parent = %q", fc.lastCreateInput.Parent)
	}
	if fc.lastEditKey != "" {
		t.Errorf("parent alone must not trigger a follow-up edit (edit key %q)", fc.lastEditKey)
	}
}

func TestCreateDryRunShowsParentInPost(t *testing.T) {
	var buf bytes.Buffer
	err := runCreate(context.Background(), &fakeClient{}, []string{
		"-p", "ABC", "-t", "Sub-task", "-s", "x", "-parent", "ABC-1", "--dry-run",
	}, &buf)
	if err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	if !strings.Contains(out, "parent: ABC-1") || strings.Contains(out, "PUT /issue") {
		t.Errorf("dry-run output = %s", out)
	}
}

// --fields-json must be visible in --dry-run output even though it cannot
// be sent for real - dry-run's job is to show intent, not to validate that
// intent is currently achievable.
func TestCreateFieldsJSONShowsInDryRunOutput(t *testing.T) {
	fc := &fakeClient{}
	var buf bytes.Buffer
	err := runCreate(context.Background(), fc, []string{
		"-p", "ABC", "-t", "Bug", "-s", "x", "--fields-json", `{"customfield_10001":"x"}`, "--dry-run",
	}, &buf)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), "customfield_10001") {
		t.Errorf("dry-run output missing the fields-json content: %s", buf.String())
	}
}

const presetConfig = `jiraSections: []
createPresets:
  deigo-story:
    project: DG
    type: Story
    board: Deigo
    sprint: active
    status: 進行中
    labels: [技術負債]
    fixVersions: [v1]
    required: [storyPoints, parent, fixVersions]
    requireOneOfLabels: [[ユーザ影響あり, ユーザ影響なし]]
`

func writePresetConfig(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yml")
	if err := os.WriteFile(path, []byte(presetConfig), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestApplyPresetLetsFlagsOverrideScalarsAndMergesLists(t *testing.T) {
	p := preset.Preset{Project: "DG", Type: "Story", Board: "Deigo", Status: "進行中", Labels: []string{"a", "b"}}
	f := applyPreset(createFlags{project: "OTHER", labels: "b,c"}, p)
	if f.project != "OTHER" || f.issueType != "Story" {
		t.Errorf("project/type = %q/%q, want OTHER/Story", f.project, f.issueType)
	}
	if f.labels != "a,b,c" {
		t.Errorf("labels = %q, want a,b,c", f.labels)
	}
	if f.board != "Deigo" || f.status != "進行中" {
		t.Errorf("board/status = %q/%q", f.board, f.status)
	}
}

// The policy fails before anything is sent, and lists every gap at once so one
// run is enough to fix them.
func TestCreatePresetRefusesWhenRequirementsAreUnmet(t *testing.T) {
	fc := &fakeClient{}
	err := runCreate(context.Background(), fc, []string{
		"--config", writePresetConfig(t), "--preset", "deigo-story", "-s", "x",
	}, &bytes.Buffer{})
	if err == nil {
		t.Fatal("want an error")
	}
	for _, want := range []string{"storyPoints", "parent", "ユーザ影響あり|ユーザ影響なし"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not name %q", err, want)
		}
	}
	if strings.Contains(err.Error(), "fixVersions") {
		t.Errorf("fixVersions came from the preset, so it is not missing: %v", err)
	}
	if len(fc.calls) != 0 {
		t.Errorf("client was called despite unmet requirements: %v", fc.calls)
	}
}

func TestCreatePresetCreatesEditsAndTransitions(t *testing.T) {
	fc := &fakeClient{createdIssue: jirapkg.Issue{Key: "DG-1"}, issue: jirapkg.Issue{Key: "DG-1"}}
	err := runCreate(context.Background(), fc, []string{
		"--config", writePresetConfig(t), "--preset", "deigo-story", "-s", "x",
		"--story-points", "3", "--parent", "DG-100", "-l", "ユーザ影響なし",
	}, &bytes.Buffer{})
	if err != nil {
		t.Fatal(err)
	}
	in := fc.lastCreateInput
	if in.ProjectKey != "DG" || in.Type != "Story" || in.Board != "Deigo" || in.Sprint != "active" {
		t.Errorf("create input = %+v", in)
	}
	if fc.lastEditInput.Labels == nil || *fc.lastEditInput.Labels != "技術負債,ユーザ影響なし" {
		t.Errorf("edit labels = %v", fc.lastEditInput.Labels)
	}
	if fc.lastTransitionTo != "進行中" {
		t.Errorf("transition = %q", fc.lastTransitionTo)
	}
}

// The issue exists by then, so its key must still reach stdout - it is what the
// caller needs to finish the move by hand.
func TestCreatePresetReportsAFailedTransitionButStillPrintsTheKey(t *testing.T) {
	fc := &fakeClient{
		createdIssue:  jirapkg.Issue{Key: "DG-1"},
		issue:         jirapkg.Issue{Key: "DG-1"},
		transitionErr: errors.New("no such transition"),
	}
	var buf bytes.Buffer
	err := runCreate(context.Background(), fc, []string{
		"--config", writePresetConfig(t), "--preset", "deigo-story", "-s", "x",
		"--story-points", "3", "--parent", "DG-100", "-l", "ユーザ影響なし",
	}, &buf)
	if err == nil || !strings.Contains(err.Error(), "DG-1") || !strings.Contains(err.Error(), "進行中") {
		t.Errorf("err = %v, want it to name the key and the status", err)
	}
	if !strings.Contains(buf.String(), "DG-1") {
		t.Errorf("stdout = %q, want the created key", buf.String())
	}
}

func TestCreatePresetDryRunShowsTheResolvedRequestAndValidation(t *testing.T) {
	fc := &fakeClient{}
	var buf bytes.Buffer
	err := runCreate(context.Background(), fc, []string{
		"--config", writePresetConfig(t), "--preset", "deigo-story", "-s", "x", "--dry-run",
	}, &buf)
	if err == nil {
		t.Error("an invalid dry-run should still exit non-zero")
	}
	if len(fc.calls) != 0 {
		t.Errorf("client was called during --dry-run: %v", fc.calls)
	}
	for _, want := range []string{"project=DG", "active on board Deigo", "進行中", "missing storyPoints"} {
		if !strings.Contains(buf.String(), want) {
			t.Errorf("dry-run output missing %q:\n%s", want, buf.String())
		}
	}
}

func TestCreatePresetUnknownNameIsAnError(t *testing.T) {
	fc := &fakeClient{}
	err := runCreate(context.Background(), fc, []string{
		"--config", writePresetConfig(t), "--preset", "nope", "-s", "x",
	}, &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), `"nope"`) {
		t.Errorf("err = %v", err)
	}
}

func TestCreatePresetStillTransitionsAfterAFailedEdit(t *testing.T) {
	fc := &fakeClient{createdIssue: jirapkg.Issue{Key: "DG-1"}, issue: jirapkg.Issue{Key: "DG-1"}, editErr: errors.New("edit boom")}
	var buf bytes.Buffer
	err := runCreate(context.Background(), fc, []string{
		"--config", writePresetConfig(t), "--preset", "deigo-story", "-s", "x",
		"--story-points", "3", "--parent", "DG-100", "-l", "ユーザ影響なし",
	}, &buf)
	if err == nil || !strings.Contains(err.Error(), "edit boom") {
		t.Errorf("err = %v, want the edit failure", err)
	}
	if fc.lastTransitionTo != "進行中" {
		t.Errorf("transition = %q, want it attempted anyway", fc.lastTransitionTo)
	}
	if !strings.Contains(buf.String(), "DG-1") {
		t.Errorf("stdout = %q, want the key", buf.String())
	}
}
