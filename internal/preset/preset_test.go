package preset

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestMergeLetsOverrideWinScalarsAndUnionsLists(t *testing.T) {
	base := Fields{Project: "DG", Priority: "Medium", Labels: []string{"a", "b"}, FixVersions: []string{"v1"}}
	over := Fields{Priority: "High", Labels: []string{"b", "c"}}
	got := Merge(base, over)
	want := Fields{
		Project: "DG", Priority: "High",
		Labels: []string{"a", "b", "c"}, FixVersions: []string{"v1"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Merge = %+v, want %+v", got, want)
	}
}

func TestMissing(t *testing.T) {
	oneOf := [][]string{{"ユーザ影響あり", "ユーザ影響なし"}}
	tests := []struct {
		name     string
		fields   Fields
		required []string
		want     []string
	}{
		{"all met", Fields{StoryPoints: "3", Parent: "E-1", Labels: []string{"ユーザ影響なし"}}, []string{"storyPoints", "parent"}, nil},
		{"lists every gap in order", Fields{}, []string{"storyPoints", "parent", "fixVersions"},
			[]string{"storyPoints", "parent", "fixVersions", "ユーザ影響あり|ユーザ影響なし"}},
		{"both of a one-of group is a violation", Fields{Labels: []string{"ユーザ影響あり", "ユーザ影響なし"}}, nil,
			[]string{"ユーザ影響あり|ユーザ影響なし (exactly one, got ユーザ影響あり,ユーザ影響なし)"}},
		{"unrelated labels do not satisfy a group", Fields{Labels: []string{"技術負債"}}, nil,
			[]string{"ユーザ影響あり|ユーザ影響なし"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Missing(tt.fields, tt.required, oneOf); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("Missing = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestValidate(t *testing.T) {
	zero := 0.0
	tests := []struct {
		name    string
		p       Preset
		wantErr string
	}{
		{"ok", Preset{Required: []string{"storyPoints"}, Board: "B", Sprint: "active"}, ""},
		{"unknown required", Preset{Required: []string{"storypoints"}}, `unknown field "storypoints"`},
		{"active sprint needs a board", Preset{Sprint: "active"}, "needs a board"},
		{"zero points", Preset{StoryPoints: &zero}, "storyPoints must be positive"},
		{"one-label group", Preset{RequireOneOfLabels: [][]string{{"a"}}}, "at least two"},
		{"labels contradict group", Preset{Labels: []string{"a", "b"}, RequireOneOfLabels: [][]string{{"a", "b"}}}, "exactly one"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.p.Validate()
			if tt.wantErr == "" {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("err = %v, want it to contain %q", err, tt.wantErr)
			}
		})
	}
}

func TestToEditCarriesOnlyWhatIsSet(t *testing.T) {
	if _, ok := ToEdit(Fields{Project: "DG", Sprint: "active"}); ok {
		t.Error("project and sprint belong to Create, so there is nothing to edit")
	}
	e, ok := ToEdit(Fields{StoryPoints: "3", Labels: []string{"a", "b"}})
	if !ok || *e.StoryPoints != "3" || *e.Labels != "a,b" || e.Parent != nil {
		t.Errorf("edit = %+v", e)
	}
}

func TestLoadFileReadsOnePreset(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yml")
	yml := `jiraSections: []
createPresets:
  story:
    type: Story
    board: Deigo
    sprint: active
    storyPoints: 3
    labels: [a]
  broken:
    required: [nope]
`
	if err := os.WriteFile(path, []byte(yml), 0o600); err != nil {
		t.Fatal(err)
	}
	p, err := LoadFile(path, "story")
	if err != nil {
		t.Fatal(err)
	}
	if p.Type != "Story" || p.Fields().StoryPoints != "3" {
		t.Errorf("preset = %+v", p)
	}
	if _, err := LoadFile(path, "missing"); err == nil || !strings.Contains(err.Error(), "no createPresets entry") {
		t.Errorf("unknown name err = %v", err)
	}
	if _, err := LoadFile(path, "broken"); err == nil || !strings.Contains(err.Error(), "unknown field") {
		t.Errorf("invalid preset err = %v", err)
	}
}

func TestResolveLetsAGivenGroupLabelReplaceThePresetsPick(t *testing.T) {
	p := Preset{
		Labels:             []string{"技術負債", "ユーザ影響あり"},
		RequireOneOfLabels: [][]string{{"ユーザ影響あり", "ユーザ影響なし"}},
	}
	got := p.Resolve(Fields{Labels: []string{"ユーザ影響なし", "x"}})
	want := []string{"技術負債", "ユーザ影響なし", "x"}
	if !reflect.DeepEqual(got.Labels, want) {
		t.Errorf("labels = %q, want %q", got.Labels, want)
	}
	if got := p.Resolve(Fields{Labels: []string{"x"}}); !reflect.DeepEqual(got.Labels, []string{"技術負債", "ユーザ影響あり", "x"}) {
		t.Errorf("unrelated override changed the group pick: %q", got.Labels)
	}
}
