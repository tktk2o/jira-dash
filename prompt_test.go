package main

import (
	"errors"
	tea "github.com/charmbracelet/bubbletea"
	"reflect"
	"strings"
	"testing"
	"time"

	"jira-dash/internal/preset"
)

func TestFilterNarrowsRowsWithoutRefetching(t *testing.T) {
	fake := fakeSearcher{}
	m := newTestModel(t, fake)
	next, _ := m.Update(fetchedMsg{idx: 0, issues: issues("ABC-1", "DEF-2"), at: time.Now()})
	m = next.(Model)

	m = press(m, "/")
	if !m.filtering {
		t.Fatal("/ should enter filter mode")
	}
	for _, r := range "DEF" {
		m = press(m, string(r))
	}
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = next.(Model)

	visible := m.sections[0].visible()
	if len(visible) != 1 || visible[0].Key != "DEF-2" {
		t.Errorf("filter did not narrow the rows: %+v", visible)
	}
	if len(m.sections[0].issues) != 2 {
		t.Error("filtering must not drop the fetched rows themselves")
	}
}

func TestEscapeClearsFilter(t *testing.T) {
	m := newTestModel(t, fakeSearcher{})
	next, _ := m.Update(fetchedMsg{idx: 0, issues: issues("ABC-1", "DEF-2"), at: time.Now()})
	m = next.(Model)
	m.sections[0].filter = "DEF"

	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	m = next.(Model)

	if m.sections[0].filter != "" {
		t.Errorf("filter = %q, want empty", m.sections[0].filter)
	}
}

func createTestModel(t *testing.T, recorded *[]NewIssueRequest) Model {
	t.Helper()
	cfg := testConfig()
	cfg.Create = []CreateKey{
		{Key: "c", Type: "Task"},
		{Key: "C", Type: "Story"},
		{Key: "s", Type: "サブタスク", Parent: true},
	}
	m := NewModel(cfg, fakeSearcher{created: recorded}, NewCache(t.TempDir()), fixedNow())
	m.width, m.height = 200, 40

	row := Issue{Key: "ABC-1", Summary: "a row", Sprint: []Sprint{
		{ID: 9, Name: "Team 0727-0731", State: "closed"},
		{ID: 13126, Name: "Team 0803-0807", State: "active"},
	}}
	row.Project.Key = "ABC"
	next, _ := m.Update(fetchedMsg{idx: 0, issues: []Issue{row}, at: fixedNow()()})
	return next.(Model)
}

// The whole point of creating from a tab: the project and sprint are taken from
// the row under the cursor, so the new issue lands beside what you were looking
// at. Only the summary is typed.
func TestCreateTakesProjectAndSprintFromTheRow(t *testing.T) {
	var got []NewIssueRequest
	m := createTestModel(t, &got)

	m = press(m, "c")
	if !m.creating {
		t.Fatal("c should open the create prompt")
	}
	for _, r := range "new thing" {
		m = press(m, string(r))
	}
	next, cmd := m.Update(tea.KeyMsg{Type: tea.KeyCtrlD})
	m = next.(Model)
	if cmd == nil {
		t.Fatal("enter should submit")
	}
	cmd() // the create runs in a tea.Cmd

	if len(got) != 1 {
		t.Fatalf("create calls = %d, want 1", len(got))
	}
	want := NewIssueRequest{Project: "ABC", Type: "Task", Summary: "new thing", Sprint: "Team 0803-0807"}
	if got[0] != want {
		t.Errorf("request = %+v, want %+v", got[0], want)
	}
	if m.creating {
		t.Error("the prompt should close on submit")
	}
}

// The key decides the type; that is how gh-dash works and it keeps the type out
// of the typed text.
func TestCreateKeyChoosesTheIssueType(t *testing.T) {
	var got []NewIssueRequest
	m := createTestModel(t, &got)

	m = press(m, "C")
	m = press(m, "x")
	next, cmd := m.Update(tea.KeyMsg{Type: tea.KeyCtrlD})
	_ = next
	cmd()

	if len(got) != 1 || got[0].Type != "Story" {
		t.Fatalf("request = %+v, want type Story", got)
	}
}

// parent: true sends the row under the cursor as the new issue's parent, and
// deliberately leaves Sprint empty: a subtask inherits its parent's sprint,
// and setting it explicitly is rejected on many Jira configurations.
func TestCreateWithParentSetsParentAndOmitsSprint(t *testing.T) {
	var got []NewIssueRequest
	m := createTestModel(t, &got)

	m = press(m, "s")
	if !m.creating {
		t.Fatal("s should open the create prompt")
	}
	for _, r := range "child thing" {
		m = press(m, string(r))
	}
	next, cmd := m.Update(tea.KeyMsg{Type: tea.KeyCtrlD})
	m = next.(Model)
	if cmd == nil {
		t.Fatal("ctrl+d should submit")
	}
	cmd()

	if len(got) != 1 {
		t.Fatalf("create calls = %d, want 1", len(got))
	}
	want := NewIssueRequest{Project: "ABC", Type: "サブタスク", Summary: "child thing", Parent: "ABC-1"}
	if got[0] != want {
		t.Errorf("request = %+v, want %+v", got[0], want)
	}
	if m.creating {
		t.Error("the prompt should close on submit")
	}
}

// Omitting parent (or parent: false) must keep today's behaviour exactly: no
// Parent, and Sprint still inherited from the row's active sprint.
func TestCreateWithoutParentKeepsSprintAndNoParent(t *testing.T) {
	var got []NewIssueRequest
	m := createTestModel(t, &got)

	m = press(m, "c")
	for _, r := range "new thing" {
		m = press(m, string(r))
	}
	next, cmd := m.Update(tea.KeyMsg{Type: tea.KeyCtrlD})
	_ = next
	cmd()

	if len(got) != 1 {
		t.Fatalf("create calls = %d, want 1", len(got))
	}
	if got[0].Parent != "" {
		t.Errorf("Parent = %q, want empty", got[0].Parent)
	}
	if got[0].Sprint != "Team 0803-0807" {
		t.Errorf("Sprint = %q, want inherited from the row", got[0].Sprint)
	}
}

func TestCreateIsCancelledByEsc(t *testing.T) {
	var got []NewIssueRequest
	m := createTestModel(t, &got)

	m = press(m, "c")
	m = press(m, "x")
	next, _ := m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	m = next.(Model)

	if m.creating {
		t.Error("esc should close the prompt")
	}
	if len(got) != 0 {
		t.Errorf("nothing should have been created: %+v", got)
	}
	// A cancelled draft must not come back on the next c.
	m = press(m, "c")
	if got := m.prompt.Value(); got != "" {
		t.Errorf("draft = %q, want empty", got)
	}
}

// An empty summary is rejected locally rather than sent: Jira requires a
// summary to create an issue, and the error would otherwise come back after
// a Jira REST round trip as an API failure.
func TestCreateRefusesAnEmptySummary(t *testing.T) {
	var got []NewIssueRequest
	m := createTestModel(t, &got)

	m = press(m, "c")
	next, cmd := m.Update(tea.KeyMsg{Type: tea.KeyCtrlD})
	m = next.(Model)

	if cmd != nil {
		t.Error("an empty summary should not submit")
	}
	if !m.creating {
		t.Error("the prompt should stay open so the summary can be typed")
	}
	if len(got) != 0 {
		t.Errorf("nothing should have been created: %+v", got)
	}
}

// A tab with no rows has no project or sprint to inherit, so there is nothing
// to create from. Better to say so than to send a request with an empty -p.
func TestCreateIsRefusedOnAnEmptySection(t *testing.T) {
	cfg := testConfig()
	cfg.Create = []CreateKey{{Key: "c", Type: "Task"}}
	m := NewModel(cfg, fakeSearcher{}, NewCache(t.TempDir()), fixedNow())
	m.width, m.height = 200, 40

	m = press(m, "c")

	if m.creating {
		t.Error("the prompt should not open with no row to inherit from")
	}
	if m.status == "" {
		t.Error("the footer should say why nothing happened")
	}
}

// Once created, the row should appear without pressing r.
func TestCreatedIssueRefetchesItsSection(t *testing.T) {
	m := createTestModel(t, nil)
	next, cmd := m.Update(createdMsg{issue: Issue{Key: "NEW-1"}, idx: 0})
	m = next.(Model)

	if cmd == nil {
		t.Error("a successful create should refresh the section it went into")
	}
	if !strings.Contains(m.status, "NEW-1") {
		t.Errorf("status = %q, want the new key in it", m.status)
	}
}

func TestCreateFailureIsReportedNotSwallowed(t *testing.T) {
	m := createTestModel(t, nil)
	next, cmd := m.Update(createdMsg{err: errors.New("boom"), idx: 0})
	m = next.(Model)

	if cmd != nil {
		t.Error("a failed create should not trigger a refresh")
	}
	if !strings.Contains(m.status, "boom") {
		t.Errorf("status = %q, want the error in it", m.status)
	}
}

// The refetch a create triggers must not blank the section: you would be
// staring at an empty list right after adding a row to it.
func TestCreateRefetchKeepsTheRowsVisible(t *testing.T) {
	m := createTestModel(t, nil)
	before := len(m.sections[0].issues)

	next, _ := m.Update(createdMsg{issue: Issue{Key: "NEW-1"}, idx: 0})
	m = next.(Model)

	if len(m.sections[0].issues) != before {
		t.Errorf("issues = %d, want the %d existing rows kept", len(m.sections[0].issues), before)
	}
}

// askTestModel is a model with one prompt: true keybinding, capturing what the
// rendered command came out as instead of running it.
func askTestModel(t *testing.T) Model {
	m := newTestModel(t, fakeSearcher{})
	m.cfg.Keybindings.Issues = []Keybinding{{
		Key: "a", Name: "ask claude", Prompt: true,
		Command: "tmux new-window claude {{.Prompt}}",
	}}
	next, _ := m.Update(fetchedMsg{idx: 0, issues: issues("ABC-1"), at: fixedNow()()})
	return settled(next.(Model))
}

// A prompt: true key must not run on the keypress - the instruction is the whole
// point, and a command launched without one is a different feature.
func TestAskKeyOpensAPromptInsteadOfRunning(t *testing.T) {
	m := askTestModel(t)

	next, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("a")})
	m = next.(Model)

	if !m.asking {
		t.Fatal("the ask prompt should be open")
	}
	if cmd != nil {
		t.Error("nothing should run until an instruction has been typed")
	}
	if !strings.Contains(m.View(), "ask claude about ABC-1") {
		t.Errorf("the prompt should name the issue: %q", m.View())
	}
}

// An empty instruction hands over an issue and nothing to do with it. The prompt
// stays open rather than launching something pointless.
func TestAskRefusesAnEmptyInstruction(t *testing.T) {
	m := askTestModel(t)
	m = press(m, "a")

	next, cmd := m.Update(tea.KeyMsg{Type: tea.KeyCtrlD})
	m = next.(Model)

	if cmd != nil || !m.asking {
		t.Error("Ctrl+d on an empty instruction should do nothing and keep the box open")
	}
}

func TestAskEscapeClosesThePrompt(t *testing.T) {
	m := askTestModel(t)
	m = press(m, "a")
	for _, r := range "hi" {
		m = press(m, string(r))
	}

	next, _ := m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	m = next.(Model)

	if m.asking || m.prompt.Value() != "" {
		t.Errorf("esc should cancel: asking=%v draft=%q", m.asking, m.prompt.Value())
	}
}

// The prompt carries the description because the preview already fetched it:
// without it the receiving end spends another 0.5-1.2s Jira REST round trip,
// and may have no credentials at all.
func TestAskPromptCarriesTheIssueAndTheInstruction(t *testing.T) {
	issue := Issue{Key: "ABC-1", Summary: "トークン更新で 500 が出る"}

	got := AskPrompt(issue, "## 再現手順\n\n1. ログインする", "影響範囲を調べて")

	for _, want := range []string{"ABC-1", "トークン更新で 500 が出る", "再現手順", "影響範囲を調べて"} {
		if !strings.Contains(got, want) {
			t.Errorf("prompt missing %q: %q", want, got)
		}
	}
}

// {{.Input}} is the other half of the box: posting a comment must send the typed
// text alone. Including the issue - as {{.Prompt}} deliberately does - would
// publish the summary and description back into the comment on Jira.
func TestInputCarriesTheTypedTextWithoutTheIssue(t *testing.T) {
	issue := Issue{Key: "ABC-1", Summary: "トークン更新で 500 が出る"}
	instruction := "こちらで再現しました"

	vars := NewAskVars(issue, AskPrompt(issue, "## 再現手順", instruction), instruction)
	got, err := RenderCommand("jira comment add {{.IssueKey}} -b {{.Input}}", vars)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if !strings.Contains(got, instruction) {
		t.Errorf("the typed text is missing: %q", got)
	}
	for _, unwanted := range []string{"トークン更新", "再現手順"} {
		if strings.Contains(got, unwanted) {
			t.Errorf("%q leaked into {{.Input}}: %q", unwanted, got)
		}
	}
}

// chooseTestModel is a model with one choices keybinding and one derived from the
// rows, over three issues whose statuses repeat.
func chooseTestModel(t *testing.T) Model {
	m := newTestModel(t, fakeSearcher{})
	m.cfg.Keybindings.Issues = []Keybinding{{
		Key: "A", Name: "assign", Command: "jira edit {{.IssueKey}} -a {{.Choice}}",
		Choices: []Choice{{Label: "自分", Value: "642a"}, {Label: "解除", Value: "null"}},
	}, {
		Key: "s", Name: "status", ChoicesFrom: choicesFromStatuses,
		Command: "jira edit {{.IssueKey}} -S {{.Choice}}",
	}}
	rows := issues("ABC-1", "ABC-2", "ABC-3")
	rows[0].Status, rows[1].Status, rows[2].Status = "進行中", "To Do", "進行中"
	next, _ := m.Update(fetchedMsg{idx: 0, issues: rows, at: fixedNow()()})
	return settled(next.(Model))
}

// A choices key must not run on the keypress: the value is the whole point, and
// `jira edit -a` with nothing to set is not a command worth sending.
func TestChoicesKeyOpensAPickerInsteadOfRunning(t *testing.T) {
	m := chooseTestModel(t)

	next, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("A")})
	m = next.(Model)

	if !m.choosing {
		t.Fatal("the picker should be open")
	}
	if cmd != nil {
		t.Error("nothing should run until a choice has been made")
	}
	view := plain(m.View())
	for _, want := range []string{"assign on ABC-1", "自分", "解除", "enter select"} {
		if !strings.Contains(view, want) {
			t.Errorf("the picker should show %q: %q", want, view)
		}
	}
}

// The label is what you pick and the value is what gets sent, because for an
// assignee the two are a name and an account id.
func TestPickerShowsLabelsAndSendsValues(t *testing.T) {
	m := chooseTestModel(t)
	m = press(m, "A")

	if got := plain(m.View()); strings.Contains(got, "642a") {
		t.Errorf("the account id should not be on screen: %q", got)
	}

	vars := NewIssueVars(Issue{Key: "ABC-1"}).WithChoice("null")
	got, err := RenderCommand("jira edit {{.IssueKey}} -a {{.Choice}}", vars)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(got, "'null'") {
		t.Errorf("the picked value is missing or unquoted: %q", got)
	}
}

// A status name has spaces in it on most sites, and the command is run through
// `sh -c`.
func TestPickedValueIsShellQuoted(t *testing.T) {
	vars := NewIssueVars(Issue{Key: "ABC-1"}).WithChoice(`In Progress'; rm -rf ~ #`)

	got, err := RenderCommand("jira edit {{.IssueKey}} -S {{.Choice}}", vars)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	body := strings.TrimPrefix(got, "jira edit 'ABC-1' -S ")
	if !strings.HasPrefix(body, "'") || !strings.HasSuffix(body, "'") {
		t.Fatalf("the value was not quoted: %s", got)
	}
	if strings.Contains(strings.ReplaceAll(body[1:len(body)-1], `'\''`, ""), "'") {
		t.Errorf("quoting was broken out of: %s", got)
	}
}

// Movement is the arrow keys, not j/k: see handleChooseKey's comment for why
// - a letter has to always mean "narrow the filter" once the box can be
// typed into, and j/k are the motion keys most likely to also be the first
// letter of something you want to type.
func TestPickerMovesAndRunsAndCancels(t *testing.T) {
	m := press(chooseTestModel(t), "A")

	next, _ := m.Update(tea.KeyMsg{Type: tea.KeyDown})
	m = next.(Model)
	if m.chooseCursor != 1 {
		t.Fatalf("cursor = %d, want 1", m.chooseCursor)
	}
	// The cursor stops at the ends rather than wrapping, the way the table's does.
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyDown})
	m = next.(Model)
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyDown})
	m = next.(Model)
	if m.chooseCursor != 1 {
		t.Errorf("cursor ran past the last entry: %d", m.chooseCursor)
	}

	next, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	after := next.(Model)
	if after.choosing {
		t.Error("enter should close the picker")
	}
	if cmd == nil {
		t.Error("enter should run the command")
	}

	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if next.(Model).choosing {
		t.Error("esc should close the picker")
	}
}

// Up must stop at 0 the same way Down stops at the last entry - handleChooseKey
// clamps both ends of the visible list, not just the far one.
func TestPickerCursorClampsAtTheTop(t *testing.T) {
	m := press(chooseTestModel(t), "A")
	if m.chooseCursor != 0 {
		t.Fatalf("cursor should start at 0, got %d", m.chooseCursor)
	}

	next, _ := m.Update(tea.KeyMsg{Type: tea.KeyUp})
	m = next.(Model)
	if m.chooseCursor != 0 {
		t.Errorf("cursor ran past the first entry: %d", m.chooseCursor)
	}
}

// Characters do not need to be adjacent, order matters, and case is ignored -
// the same contract an fzf-style filter promises everywhere else.
func TestFuzzyMatchAcceptsInOrderNonAdjacentCaseInsensitiveChars(t *testing.T) {
	for _, tc := range []struct {
		name, label, query string
		want               bool
	}{
		{"scattered chars in order match", "Kato Takuto", "ka", true},
		{"scattered chars in order match, second candidate", "Kenji Asano", "ka", true},
		{"different case still matches", "Kato Takuto", "KA", true},
		{"a char absent from the label does not match", "Kato Takuto", "kz", false},
		{"chars present but out of order do not match", "Ab", "ba", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, ok := fuzzyMatch(tc.label, tc.query)
			if ok != tc.want {
				t.Errorf("fuzzyMatch(%q, %q) ok = %v, want %v", tc.label, tc.query, ok, tc.want)
			}
		})
	}
}

// An empty query matches everything at rank 0, which is what lets
// visibleChoices return the full, unranked list the instant the picker opens
// before anything has been typed.
func TestFuzzyMatchWithEmptyQueryMatchesEverythingAtRankZero(t *testing.T) {
	for _, label := range []string{"", "anything", "何でも"} {
		rank, ok := fuzzyMatch(label, "")
		if !ok || rank != 0 {
			t.Errorf("fuzzyMatch(%q, \"\") = (%d, %v), want (0, true)", label, rank, ok)
		}
	}
}

// Japanese labels are matched rune by rune, not byte by byte - a naive byte
// comparison would either miss every multi-byte character or match on a
// continuation byte that happens to coincide with an ASCII query rune.
func TestFuzzyMatchOnJapaneseText(t *testing.T) {
	for _, tc := range []struct {
		name, label, query string
		want               bool
	}{
		{"in-order subsequence of a Japanese name matches", "加藤拓人", "加人", true},
		{"a kana not in the label does not match", "加藤拓人", "藤木", false},
		{"full label as the query matches", "進行中", "進行中", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, ok := fuzzyMatch(tc.label, tc.query)
			if ok != tc.want {
				t.Errorf("fuzzyMatch(%q, %q) ok = %v, want %v", tc.label, tc.query, ok, tc.want)
			}
		})
	}
}

// Equal-span matches are ordered by their start position.
func TestFuzzyRankSortsEarlierTighterMatchesFirst(t *testing.T) {
	// "ab": both matches are adjacent, but Abacus starts first.
	rankAbacus, ok := fuzzyMatch("Abacus", "ab")
	if !ok {
		t.Fatal("Abacus should match \"ab\"")
	}
	rankCab, ok := fuzzyMatch("Cab", "ab")
	if !ok {
		t.Fatal("Cab should match \"ab\"")
	}
	if rankAbacus >= rankCab {
		t.Errorf("rank(Abacus)=%d should be less than rank(Cab)=%d", rankAbacus, rankCab)
	}

	m := chooseTestModel(t)
	m.chooseList = []Choice{{Value: "Cab"}, {Value: "Abacus"}}
	m.chooseFilter = "ab"

	got := m.visibleChoices()
	if len(got) != 2 || got[0].Value != "Abacus" || got[1].Value != "Cab" {
		t.Errorf("visibleChoices = %+v, want Abacus ranked above Cab", got)
	}
}

func TestFuzzyRankPrefersACompactLaterMatchToAScatteredEarlierOne(t *testing.T) {
	scattered, _ := fuzzyMatch("axb", "ab")
	compact, _ := fuzzyMatch("zab", "ab")
	if compact >= scattered {
		t.Fatalf("compact rank %d should beat scattered rank %d", compact, scattered)
	}
}

// Typing narrows the list under a cursor that has already moved down it, and
// the risk this guards is a crash, not just a wrong answer: enter used to
// index chooseList directly, so a cursor left at 2 with only 1 match
// remaining would have been an index out of range.
func TestChoosePickerFilterClampsTheCursorAndEnterSelectsThePostClampEntry(t *testing.T) {
	m := chooseTestModel(t)
	m.cfg.Keybindings.Issues = append(m.cfg.Keybindings.Issues, Keybinding{
		Key: "z", Name: "zone", Command: "true",
		Choices: []Choice{{Value: "Alice"}, {Value: "Bob"}, {Value: "Carl"}},
	})
	m = press(m, "z")

	next, _ := m.Update(tea.KeyMsg{Type: tea.KeyDown})
	m = next.(Model)
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyDown})
	m = next.(Model)
	if m.chooseCursor != 2 {
		t.Fatalf("cursor = %d, want 2 (on Carl)", m.chooseCursor)
	}

	// Narrows to just "Bob": the cursor at 2 no longer has an entry.
	m = press(m, "b")
	if got := len(m.visibleChoices()); got != 1 {
		t.Fatalf("expected exactly Bob to match, got %d entries", got)
	}
	if m.chooseCursor != 0 {
		t.Errorf("cursor = %d, want clamped to 0", m.chooseCursor)
	}

	// The value enter would have sent, read off the post-clamp entry rather
	// than assumed: this is the assertion that would have caught the bug, since
	// indexing chooseList with the unclamped cursor sent the wrong value (or
	// panicked) instead of Bob's.
	selected := m.visibleChoices()[m.chooseCursor]
	if selected.Value != "Bob" {
		t.Fatalf("the post-clamp entry is %q, want Bob", selected.Value)
	}

	next, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if next.(Model).choosing {
		t.Error("enter should close the picker")
	}
	if cmd == nil {
		t.Error("enter should run the command")
	}
}

// Clearing the filter has to bring back every original entry in its original
// order, not just the ones that happened to be on screen while it was narrowed.
func TestEmptyChoosePickerFilterRestoresTheFullOriginalOrder(t *testing.T) {
	m := chooseTestModel(t)
	original := []Choice{{Value: "Carl"}, {Value: "Alice"}, {Value: "Bob"}}
	m.chooseList = original

	m.chooseFilter = "ali"
	if got := m.visibleChoices(); len(got) != 1 || got[0].Value != "Alice" {
		t.Fatalf("filtered = %+v, want only Alice", got)
	}

	m.chooseFilter = ""
	got := m.visibleChoices()
	if !reflect.DeepEqual(got, original) {
		t.Errorf("visibleChoices() with no filter = %+v, want the original order %+v", got, original)
	}
}

// The one real design decision this feature required: whether j/k move the
// cursor or land in the filter buffer while the picker is open. They land in
// the buffer - see handleChooseKey's comment for why - and this is the test
// that would fail if that regressed back to moving the cursor.
func TestTypingJIntoThePickerFilterFiltersRatherThanMovingTheCursor(t *testing.T) {
	m := chooseTestModel(t)
	m.cfg.Keybindings.Issues = append(m.cfg.Keybindings.Issues, Keybinding{
		Key: "z", Name: "zone", Command: "true",
		Choices: []Choice{{Value: "Alice"}, {Value: "Jane"}, {Value: "Bob"}},
	})
	m = press(m, "z")

	m = press(m, "j")

	if m.chooseCursor != 0 {
		t.Errorf("cursor = %d, want 0 - j must not move it while filtering", m.chooseCursor)
	}
	if m.chooseFilter != "j" {
		t.Errorf("chooseFilter = %q, want %q", m.chooseFilter, "j")
	}
	got := m.visibleChoices()
	if len(got) != 1 || got[0].Value != "Jane" {
		t.Errorf("visibleChoices = %+v, want only Jane", got)
	}
}

// choicesFrom: statuses is the only list jhd can derive, and it is worth knowing
// exactly what it is: the statuses the rows in view carry, deduplicated, in the
// order they first appear. A status no row has is not offered.
func TestStatusChoicesComeFromTheRowsInView(t *testing.T) {
	m := press(chooseTestModel(t), "s")

	var got []string
	for _, c := range m.chooseList {
		got = append(got, c.Value)
	}
	if want := []string{"進行中", "To Do"}; !reflect.DeepEqual(got, want) {
		t.Errorf("choices = %v, want %v", got, want)
	}
}

// An empty tab has no row to derive statuses from, and nothing to set them on.
func TestPickerRefusesWhenThereIsNothingToPickFrom(t *testing.T) {
	m := newTestModel(t, fakeSearcher{})
	m.cfg.Keybindings.Issues = []Keybinding{{
		Key: "s", Name: "status", ChoicesFrom: choicesFromStatuses, Command: "true",
	}}
	next, _ := m.Update(fetchedMsg{idx: 0, at: fixedNow()()})
	m = settled(next.(Model))

	m = press(m, "s")

	if m.choosing {
		t.Error("the picker should not open with nothing to pick")
	}
	if m.status == "" {
		t.Error("refusing silently leaves the key looking broken")
	}
}

// liveChoicesTestModel is a model with one choicesFrom: transitions and one
// choicesFrom: assignees keybinding, over one issue - the two sources that need
// an API call before the picker has anything to show.
func liveChoicesTestModel(t *testing.T, s fakeSearcher) Model {
	m := newTestModel(t, s)
	m.cfg.Keybindings.Issues = []Keybinding{{
		Key: "s", Name: "status", ChoicesFrom: choicesFromTransitions,
		Command: "jira edit {{.IssueKey}} -S {{.Choice}}",
	}, {
		Key: "A", Name: "assign", ChoicesFrom: choicesFromAssignees,
		Command: "jira edit {{.IssueKey}} -a {{.Choice}}",
	}}
	next, _ := m.Update(fetchedMsg{idx: 0, issues: issues("ABC-1"), at: fixedNow()()})
	return settled(next.(Model))
}

// The picker must not open on the keypress that starts the fetch: an empty box
// while the call is in flight reads as a broken key, which is exactly what a
// still-loading picker looks like.
func TestChoicesFromTransitionsDoesNotOpenUntilTheReplyArrives(t *testing.T) {
	m := liveChoicesTestModel(t, fakeSearcher{})

	next, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("s")})
	m = next.(Model)

	if m.choosing {
		t.Fatal("the picker should not open before the transitions have arrived")
	}
	if cmd == nil {
		t.Fatal("pressing the key should start the fetch")
	}
	if m.status == "" {
		t.Error("the footer should say something is loading")
	}
}

// Once the reply lands, the picker opens with the transition names it carried -
// label and value both the name, since jira edit -S resolves a name to a
// transition id itself and always has.
func TestChoicesFromTransitionsOpensWithTheRealTransitions(t *testing.T) {
	m := liveChoicesTestModel(t, fakeSearcher{transitions: []Transition{
		{ID: "11", Name: "In Progress"}, {ID: "21", Name: "Done"},
	}})
	m = press(m, "s")

	next, _ := m.Update(choicesLoadedMsg{
		seq: m.chooseSeq, key: "ABC-1", kbKey: "s",
		list: []Choice{{Value: "In Progress"}, {Value: "Done"}},
	})
	m = next.(Model)

	if !m.choosing {
		t.Fatal("the picker should be open now that the transitions have arrived")
	}
	var got []string
	for _, c := range m.chooseList {
		got = append(got, c.Value)
	}
	if want := []string{"In Progress", "Done"}; !reflect.DeepEqual(got, want) {
		t.Errorf("choices = %v, want %v", got, want)
	}
}

// Label is the display name and value is the account id: an assignee is picked
// by name and sent as the id jira edit -a actually wants.
func TestChoicesFromAssigneesOpensWithLabelAndAccountID(t *testing.T) {
	m := liveChoicesTestModel(t, fakeSearcher{assignableUsers: []User{
		{AccountID: "acc-1", DisplayName: "誰か"},
	}})
	m = press(m, "A")

	next, _ := m.Update(choicesLoadedMsg{
		seq: m.chooseSeq, key: "ABC-1", kbKey: "A",
		list: []Choice{{Label: "誰か", Value: "acc-1"}},
	})
	m = next.(Model)

	if !m.choosing || len(m.chooseList) != 1 {
		t.Fatal("the picker should be open with the one assignable user")
	}
	if got := m.chooseList[0]; got.Label != "誰か" || got.Value != "acc-1" {
		t.Errorf("got %+v, want label 誰か / value acc-1", got)
	}
}

// Exercises the real command the keypress returns, not a hand-built message:
// it must call Transitions with the row under the cursor's key, and the
// resulting message must be the one Update opens the picker on.
func TestChoicesFromTransitionsCommandCallsTheAPIWithTheSelectedIssue(t *testing.T) {
	var calledWith []string
	m := liveChoicesTestModel(t, fakeSearcher{
		transitions:           []Transition{{ID: "11", Name: "In Progress"}},
		transitionsCalledWith: &calledWith,
	})

	next, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("s")})
	m = next.(Model)
	if cmd == nil {
		t.Fatal("pressing the key should start the fetch")
	}
	batch, ok := cmd().(tea.BatchMsg)
	if !ok {
		t.Fatalf("got %T, want a batch of the fetch and the spinner tick", cmd())
	}
	var got *choicesLoadedMsg
	for _, c := range batch {
		if msg, ok := c().(choicesLoadedMsg); ok {
			got = &msg
		}
	}
	if got == nil {
		t.Fatal("the batch should contain the fetch's own message")
	}
	if want := []string{"ABC-1"}; !reflect.DeepEqual(calledWith, want) {
		t.Errorf("Transitions was called with %v, want %v", calledWith, want)
	}
	if got.list[0].Value != "In Progress" {
		t.Errorf("choicesLoadedMsg carried %v, want the transition's name", got.list)
	}

	next, _ = m.Update(*got)
	if !next.(Model).choosing {
		t.Error("Update should open the picker on this message")
	}
}

// A failed fetch must say so and open nothing - a broken picker is worse than a
// footer message.
func TestChoicesFromTransitionsReportsAFailureInTheFooter(t *testing.T) {
	m := liveChoicesTestModel(t, fakeSearcher{})
	m = press(m, "s")

	next, _ := m.Update(choicesLoadedMsg{seq: m.chooseSeq, key: "ABC-1", kbKey: "s", err: errors.New("boom")})
	m = next.(Model)

	if m.choosing {
		t.Error("a failed fetch must not open the picker")
	}
	if m.status == "" {
		t.Error("a failed fetch must say so in the footer")
	}
}

// An issue with no transitions available is the same "nothing to pick from" as
// an empty choices list - reported, not a silently empty box.
func TestChoicesFromTransitionsWithNoneAvailableReportsRatherThanOpeningEmpty(t *testing.T) {
	m := liveChoicesTestModel(t, fakeSearcher{})
	m = press(m, "s")

	next, _ := m.Update(choicesLoadedMsg{seq: m.chooseSeq, key: "ABC-1", kbKey: "s"})
	m = next.(Model)

	if m.choosing {
		t.Error("an empty result must not open the picker")
	}
	if m.status == "" {
		t.Error("an empty result should still say something, not silently do nothing")
	}
}

// A reply for a fetch a later keypress has already superseded must not open a
// picker nobody is waiting for anymore.
func TestStaleChoicesReplyIsDropped(t *testing.T) {
	m := liveChoicesTestModel(t, fakeSearcher{})
	m = press(m, "s")
	staleSeq := m.chooseSeq
	m = press(m, "A") // a second fetch starts; chooseSeq moves on.

	next, _ := m.Update(choicesLoadedMsg{
		seq: staleSeq, key: "ABC-1", kbKey: "s", list: []Choice{{Value: "In Progress"}},
	})
	m = next.(Model)

	if m.choosing {
		t.Error("the superseded reply must not open a picker")
	}
}

// A reply that arrives after the cursor has moved to another issue must not
// open a picker about the row it was fetched for - it would attach one issue's
// transitions to whatever row is under the cursor now.
func TestChoicesReplyForAnIssueTheCursorHasLeftIsDropped(t *testing.T) {
	m := liveChoicesTestModel(t, fakeSearcher{})
	m = press(m, "s")
	seq := m.chooseSeq
	// The cursor moves to a different section before the reply arrives.
	next, _ := m.Update(fetchedMsg{idx: 1, issues: issues("XYZ-1"), at: fixedNow()()})
	m = settled(next.(Model))
	m.active = 1

	next, _ = m.Update(choicesLoadedMsg{
		seq: seq, key: "ABC-1", kbKey: "s", list: []Choice{{Value: "In Progress"}},
	})
	m = next.(Model)

	if m.choosing {
		t.Error("a reply for a row the cursor has left must not open a picker")
	}
}

// The box has to be exactly as tall as promptLines says, because that is what the
// table's height is calculated from. It has been wrong once: an entry filled to
// the box's own width wrapped inside lipgloss's padding, and every line in the
// list became two.
func TestPickerBoxIsAsTallAsTheLayoutWasToldItIs(t *testing.T) {
	m := press(chooseTestModel(t), "A")

	box := renderPromptBox(m, choosePromptTitle(m),
		renderChoices(m, max(0, m.tableWidth()-6)), "enter select", m.tableWidth())

	if got, want := strings.Count(box, "\n")+1, m.promptLines(); got != want {
		t.Errorf("the box drew %d lines, promptLines says %d", got, want)
	}
}

// "*no description*" is this program's own words for an absent body, not
// something the issue says. Forwarding it would have Claude answer about it.
func TestAskPromptLeavesOutAnAbsentDescription(t *testing.T) {
	issue := Issue{Key: "ABC-1", Summary: "a title"}

	for _, body := range []string{"", "  ", "*no description*"} {
		if got := AskPrompt(issue, body, "do the thing"); strings.Contains(got, "no description") {
			t.Errorf("body %q leaked into the prompt: %q", body, got)
		}
	}
}

// A title and a description are free text from whoever filed the issue, and the
// prompt becomes one shell argument.
func TestAskPromptIsShellQuotedLikeEveryOtherVariable(t *testing.T) {
	issue := Issue{Key: "ABC-1", Summary: `x'; rm -rf ~ #`}

	vars := NewAskVars(issue, AskPrompt(issue, "", "go"), "go")
	got, err := RenderCommand("claude {{.Prompt}}", vars)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	body := strings.TrimPrefix(got, "claude ")
	if !strings.HasPrefix(body, "'") || !strings.HasSuffix(body, "'") {
		t.Fatalf("the prompt was not quoted: %s", got)
	}
	if strings.Contains(strings.ReplaceAll(body[1:len(body)-1], `'\''`, ""), "'") {
		t.Errorf("quoting was broken out of: %s", got)
	}
}

// A key without prompt: true still runs at once - that shape is right for a
// fixed command, and it is what the existing keys are.
func TestAKeyWithoutPromptStillRunsImmediately(t *testing.T) {
	m := newTestModel(t, fakeSearcher{})
	m.cfg.Keybindings.Issues = []Keybinding{{Key: "o", Command: "true"}}
	next, _ := m.Update(fetchedMsg{idx: 0, issues: issues("ABC-1"), at: fixedNow()()})
	m = settled(next.(Model))

	next, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("o")})
	if next.(Model).asking {
		t.Error("a key without prompt: true must not open the prompt")
	}
	if cmd == nil {
		t.Error("it should run at once")
	}
}

// Space arrives as its own key type rather than as a rune, so without a case for
// it the filter could only ever hold one word - and a summary is where you want
// two.
func TestFilterAcceptsSpaces(t *testing.T) {
	m := newTestModel(t, fakeSearcher{})
	next, _ := m.Update(fetchedMsg{idx: 0, issues: issues("ABC-1"), at: fixedNow()()})
	m = settled(next.(Model))

	m = press(m, "/")
	for _, k := range []tea.KeyMsg{
		{Type: tea.KeyRunes, Runes: []rune("two")},
		{Type: tea.KeySpace, Runes: []rune(" ")},
		{Type: tea.KeyRunes, Runes: []rune("words")},
	} {
		next, _ = m.Update(k)
		m = next.(Model)
	}
	if m.filterDraft != "two words" {
		t.Errorf("filterDraft = %q, want %q", m.filterDraft, "two words")
	}
}

func TestBuildCreateRequest(t *testing.T) {
	row := Issue{Key: "ABC-1", Sprint: []Sprint{{ID: 1, Name: "Team 1", State: "active"}}}
	row.Project.Key = "ABC"
	story := &preset.Preset{
		Project: "DG", Type: "Story", Board: "Deigo", Sprint: "active", Status: "進行中",
		Labels: []string{"技術負債"}, Required: []string{"storyPoints", "parent", "sprint"},
		RequireOneOfLabels: [][]string{{"ユーザ影響あり", "ユーザ影響なし"}},
	}
	tests := []struct {
		name        string
		ck          CreateKey
		pp          *preset.Preset
		want        NewIssueRequest
		wantMissing []string
		wantStatus  string
	}{
		{"no preset inherits from the row", CreateKey{Type: "Task"}, nil,
			NewIssueRequest{Project: "ABC", Type: "Task", Summary: "s", Sprint: "Team 1"}, nil, ""},
		{"preset project and sprint override the row", CreateKey{}, story,
			NewIssueRequest{Project: "DG", Type: "Story", Summary: "s", Sprint: "active", Board: "Deigo"},
			[]string{"storyPoints", "parent", "ユーザ影響あり|ユーザ影響なし"}, "進行中"},
		{"key type wins over preset type", CreateKey{Type: "Task"}, story,
			NewIssueRequest{Project: "DG", Type: "Task", Summary: "s", Sprint: "active", Board: "Deigo"},
			[]string{"storyPoints", "parent", "ユーザ影響あり|ユーザ影響なし"}, "進行中"},
		{"row sprint is not carried into another project", CreateKey{Type: "Task"},
			&preset.Preset{Project: "DG"},
			NewIssueRequest{Project: "DG", Type: "Task", Summary: "s"}, nil, ""},
		{"parent create takes the row as parent and no sprint", CreateKey{Type: "サブタスク", Parent: true},
			&preset.Preset{Sprint: "Team", Required: []string{"parent", "sprint"}},
			NewIssueRequest{Project: "ABC", Type: "サブタスク", Summary: "s", Parent: "ABC-1"}, []string{"sprint"}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, missing := buildCreateRequest(tt.ck, tt.pp, row, "", "s")
			after := got.After
			got.After = nil
			if got != tt.want {
				t.Errorf("request = %+v, want %+v", got, tt.want)
			}
			if !reflect.DeepEqual(missing, tt.wantMissing) {
				t.Errorf("missing = %q, want %q", missing, tt.wantMissing)
			}
			if tt.pp == nil {
				if after != nil {
					t.Errorf("After = %+v, want nil without a preset", after)
				}
				return
			}
			if after.Status != tt.wantStatus {
				t.Errorf("status = %q, want %q", after.Status, tt.wantStatus)
			}
		})
	}
}

func TestCreatedStatus(t *testing.T) {
	tests := []struct {
		warnings, missing []string
		want              string
	}{
		{nil, nil, "created ABC-2"},
		{nil, []string{"storyPoints", "parent"}, "created ABC-2 - missing: storyPoints, parent"},
		{[]string{"not moved to 進行中: x"}, []string{"parent"}, "created ABC-2 (not moved to 進行中: x) - missing: parent"},
	}
	for _, tt := range tests {
		if got := createdStatus("ABC-2", tt.warnings, tt.missing); got != tt.want {
			t.Errorf("createdStatus = %q, want %q", got, tt.want)
		}
	}
}

func TestBuildCreateRequestUnderAnEpic(t *testing.T) {
	row := Issue{Key: "ABC-1", Sprint: []Sprint{{ID: 1, Name: "Team 1", State: "active"}}}
	row.Project.Key = "ABC"
	story := &preset.Preset{
		Project: "DG", Type: "Story", Board: "Deigo", Sprint: "active", Status: "進行中",
		Parent: "DG-1", Required: []string{"parent", "sprint"},
	}
	got, missing := buildCreateRequest(CreateKey{ParentFrom: parentFromEpics}, story, row, "DG-100", "s")
	if got.After == nil || got.After.Fields.Parent != "" {
		t.Errorf("preset parent must not overwrite the epic via the follow-up edit: %+v", got.After)
	}
	got.After = nil
	want := NewIssueRequest{Project: "DG", Type: "Story", Summary: "s", Sprint: "active", Board: "Deigo", Parent: "DG-100"}
	if got != want {
		t.Errorf("request = %+v, want %+v", got, want)
	}
	if len(missing) != 0 {
		t.Errorf("missing = %q, want none: parent and sprint are both set", missing)
	}

	got, _ = buildCreateRequest(CreateKey{Type: "Task", ParentFrom: parentFromEpics}, nil, row, "ABC-9", "s")
	if got.Parent != "ABC-9" || got.Sprint != "Team 1" {
		t.Errorf("without a preset the epic is the parent and the row's sprint is kept: %+v", got)
	}
}

func TestEpicsJQL(t *testing.T) {
	want := "project = DG AND issuetype = Epic AND statusCategory != Done ORDER BY updated DESC"
	if got := epicsJQL("DG"); got != want {
		t.Errorf("epicsJQL = %q, want %q", got, want)
	}
}

func epicsTestModel(t *testing.T, s fakeSearcher) Model {
	t.Helper()
	cfg := testConfig()
	cfg.CreatePresets = map[string]preset.Preset{
		"story": {Project: "DG", Type: "Story", Sprint: "active", Board: "Deigo", Status: "進行中"},
	}
	cfg.Create = []CreateKey{{Key: "E", Preset: "story", ParentFrom: parentFromEpics}}
	m := NewModel(cfg, s, NewCache(t.TempDir()), fixedNow())
	m.width, m.height = 200, 40
	row := Issue{Key: "ABC-1", Summary: "a row"}
	row.Project.Key = "ABC"
	next, _ := m.Update(fetchedMsg{idx: 0, issues: []Issue{row}, at: fixedNow()()})
	return next.(Model)
}

func runCmd(t *testing.T, m Model, cmd tea.Cmd) Model {
	t.Helper()
	if cmd == nil {
		t.Fatal("expected a command")
	}
	// Batches (fetch + spinner tick) are not executed here; find the epics reply.
	if msg := cmd(); msg != nil {
		if b, ok := msg.(tea.BatchMsg); ok {
			for _, c := range b {
				if r, ok := c().(epicsLoadedMsg); ok {
					next, _ := m.Update(r)
					return next.(Model)
				}
			}
			t.Fatal("no epicsLoadedMsg in batch")
		}
		next, _ := m.Update(msg)
		return next.(Model)
	}
	return m
}

func TestParentFromEpicsPicksThenAsksThenCreates(t *testing.T) {
	var created []NewIssueRequest
	jql := epicsJQL("DG")
	m := epicsTestModel(t, fakeSearcher{created: &created, issues: map[string][]Issue{
		jql: {{Key: "DG-10", Summary: "Alpha"}, {Key: "DG-11", Summary: "Beta"}},
	}})

	next, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("E")})
	m = next.(Model)
	if !m.loadingChoices || m.choosing || m.creating {
		t.Fatalf("should be loading only: loading=%v choosing=%v creating=%v", m.loadingChoices, m.choosing, m.creating)
	}
	m = runCmd(t, m, cmd)
	if !m.choosing || len(m.chooseList) != 2 || m.chooseList[0].Name() != "DG-10 Alpha" {
		t.Fatalf("picker = %v %+v", m.choosing, m.chooseList)
	}

	for _, r := range "beta" {
		m = press(m, string(r))
	}
	if got := m.visibleChoices(); len(got) != 1 || got[0].Value != "DG-11" {
		t.Fatalf("filter did not narrow to DG-11: %+v", got)
	}
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = next.(Model)
	if m.choosing || !m.creating || m.createEpic != "DG-11" {
		t.Fatalf("after pick: choosing=%v creating=%v epic=%q", m.choosing, m.creating, m.createEpic)
	}

	for _, r := range "hello" {
		m = press(m, string(r))
	}
	next, cmd = m.Update(tea.KeyMsg{Type: tea.KeyCtrlD})
	m = next.(Model)
	if cmd == nil {
		t.Fatal("ctrl+d should create")
	}
	cmd()
	if len(created) != 1 {
		t.Fatalf("created %d issues, want 1", len(created))
	}
	got := created[0]
	if got.Parent != "DG-11" || got.Project != "DG" || got.Type != "Story" || got.Sprint != "active" || got.Summary != "hello" {
		t.Errorf("request = %+v", got)
	}
}

func TestParentFromEpicsEscCancelsAtEitherStep(t *testing.T) {
	var created []NewIssueRequest
	m := epicsTestModel(t, fakeSearcher{created: &created, issues: map[string][]Issue{
		epicsJQL("DG"): {{Key: "DG-10", Summary: "Alpha"}},
	}})
	next, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("E")})
	m = runCmd(t, next.(Model), cmd)

	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	m = next.(Model)
	if m.choosing || m.pickingEpic || m.creating {
		t.Fatal("esc in the picker should cancel the whole create")
	}

	next, cmd = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("E")})
	m = runCmd(t, next.(Model), cmd)
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = next.(Model)
	if !m.creating {
		t.Fatal("expected the summary box")
	}
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	m = next.(Model)
	if m.creating || m.createEpic != "" || len(created) != 0 {
		t.Errorf("esc at the summary step should cancel: creating=%v epic=%q created=%d", m.creating, m.createEpic, len(created))
	}
}

func TestParentFromEpicsReportsEmptyAndError(t *testing.T) {
	m := epicsTestModel(t, fakeSearcher{})
	next, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("E")})
	got := runCmd(t, next.(Model), cmd)
	if got.choosing || got.loadingChoices || !strings.Contains(got.status, "no open epics in DG") {
		t.Errorf("empty: choosing=%v loading=%v status=%q", got.choosing, got.loadingChoices, got.status)
	}

	m = epicsTestModel(t, fakeSearcher{})
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("E")})
	m = next.(Model)
	next, _ = m.Update(epicsLoadedMsg{seq: m.chooseSeq, key: "ABC-1", project: "DG", err: errors.New("boom")})
	m = next.(Model)
	if m.choosing || !strings.Contains(m.status, "boom") {
		t.Errorf("error: choosing=%v status=%q", m.choosing, m.status)
	}
}

func TestEpicsReplyIsDroppedWhenStale(t *testing.T) {
	m := epicsTestModel(t, fakeSearcher{})
	next, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("E")})
	m = next.(Model)
	next, _ = m.Update(epicsLoadedMsg{seq: m.chooseSeq - 1, key: "ABC-1", project: "DG",
		list: []Choice{{Value: "DG-1"}}})
	if next.(Model).choosing {
		t.Error("a superseded reply must not open the picker")
	}
}
