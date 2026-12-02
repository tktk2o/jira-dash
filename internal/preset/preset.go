// Package preset holds the create presets: named bundles of defaults and
// required-field rules that make ticket creation follow a team policy. It is
// pure data and logic - the CLI and the dashboard each do their own I/O around
// it - so the same rule cannot drift between the two entry points.
package preset

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"

	jirapkg "jira-dash/internal/jira"
)

// Preset is one `createPresets:` entry. Everything is optional: a preset that
// names only required fields is a pure policy check.
type Preset struct {
	Project string `yaml:"project"`
	Type    string `yaml:"type"`
	// Board scopes Sprint. Without it a sprint is looked up across every board of
	// the project, which cannot answer "the active sprint of board X".
	Board string `yaml:"board"`
	// Sprint is "active" (the one active sprint of Board) or a sprint name
	// prefix, matched like `jira create --sprint`.
	Sprint string `yaml:"sprint"`
	// Status (a transition name or the status it lands on) is moved to after create. Jira has no way to create straight into a
	// status, so this is a transition, and it can fail independently of the create.
	Status string `yaml:"status"`
	// StoryPoints is a pointer so that an omitted key differs from an explicit 0.
	StoryPoints *float64 `yaml:"storyPoints"`
	Labels      []string `yaml:"labels"`
	FixVersions []string `yaml:"fixVersions"`
	Components  []string `yaml:"components"`
	Parent      string   `yaml:"parent"`
	Assignee    string   `yaml:"assignee"`
	Priority    string   `yaml:"priority"`

	// Required names the fields that must be set before the create is sent.
	Required []string `yaml:"required"`
	// RequireOneOfLabels lists groups of labels of which exactly one must be set,
	// e.g. [ユーザ影響あり, ユーザ影響なし]. Exactly one rather than at least one:
	// both at once contradicts itself, and is the mistake the policy exists to catch.
	RequireOneOfLabels [][]string `yaml:"requireOneOfLabels"`
}

// Fields is the part of a create the preset can default and a policy can
// require. Scalars are strings, as the CLI flags are; lists are real slices so
// merging can dedup.
type Fields struct {
	Project, Type, Sprint                         string
	Assignee, Priority, Parent, StoryPoints, Team string
	StartDate, TargetStart, Due                   string
	Labels, FixVersions, Components               []string
}

// requirable maps every name `required:` accepts to the test for it being set.
var requirable = map[string]func(Fields) bool{
	"storyPoints": func(f Fields) bool { return f.StoryPoints != "" },
	"parent":      func(f Fields) bool { return f.Parent != "" },
	"fixVersions": func(f Fields) bool { return len(f.FixVersions) > 0 },
	"sprint":      func(f Fields) bool { return f.Sprint != "" },
	"assignee":    func(f Fields) bool { return f.Assignee != "" },
	"components":  func(f Fields) bool { return len(f.Components) > 0 },
	"priority":    func(f Fields) bool { return f.Priority != "" },
	"labels":      func(f Fields) bool { return len(f.Labels) > 0 },
	"team":        func(f Fields) bool { return f.Team != "" },
	"startDate":   func(f Fields) bool { return f.StartDate != "" },
	"targetStart": func(f Fields) bool { return f.TargetStart != "" },
	"due":         func(f Fields) bool { return f.Due != "" },
}

// RequirableNames is every accepted `required:` entry, sorted for error messages.
func RequirableNames() []string {
	names := make([]string, 0, len(requirable))
	for n := range requirable {
		names = append(names, n)
	}
	slices.Sort(names)
	return names
}

// Fields is what the preset itself supplies.
func (p Preset) Fields() Fields {
	f := Fields{
		Project:     p.Project,
		Type:        p.Type,
		Sprint:      p.Sprint,
		Assignee:    p.Assignee,
		Priority:    p.Priority,
		Parent:      p.Parent,
		Labels:      slices.Clone(p.Labels),
		FixVersions: slices.Clone(p.FixVersions),
		Components:  slices.Clone(p.Components),
	}
	if p.StoryPoints != nil {
		f.StoryPoints = strconv.FormatFloat(*p.StoryPoints, 'f', -1, 64)
	}
	return f
}

// Merge layers over on top of base: a non-empty scalar in over wins, and lists
// are the union with base's entries first. Union rather than replace so a flag
// adds to the policy's labels instead of silently dropping them.
func Merge(base, over Fields) Fields {
	pick := func(b, o string) string {
		if o != "" {
			return o
		}
		return b
	}
	return Fields{
		Project:     pick(base.Project, over.Project),
		Type:        pick(base.Type, over.Type),
		Sprint:      pick(base.Sprint, over.Sprint),
		Assignee:    pick(base.Assignee, over.Assignee),
		Priority:    pick(base.Priority, over.Priority),
		Parent:      pick(base.Parent, over.Parent),
		StoryPoints: pick(base.StoryPoints, over.StoryPoints),
		Team:        pick(base.Team, over.Team),
		StartDate:   pick(base.StartDate, over.StartDate),
		TargetStart: pick(base.TargetStart, over.TargetStart),
		Due:         pick(base.Due, over.Due),
		Labels:      union(base.Labels, over.Labels),
		FixVersions: union(base.FixVersions, over.FixVersions),
		Components:  union(base.Components, over.Components),
	}
}

// Resolve is Merge(p.Fields(), over) with one more rule: a label in over that
// belongs to a requireOneOfLabels group replaces the preset's own pick from that
// group. Plain union would keep both, and the policy would then reject a
// perfectly deliberate override.
func (p Preset) Resolve(over Fields) Fields {
	base := p.Fields()
	for _, group := range p.RequireOneOfLabels {
		if countIn(over.Labels, group) == 0 {
			continue
		}
		base.Labels = slices.DeleteFunc(base.Labels, func(l string) bool {
			return slices.Contains(group, l) && !slices.Contains(over.Labels, l)
		})
	}
	return Merge(base, over)
}

func union(a, b []string) []string {
	var out []string
	for _, s := range slices.Concat(a, b) {
		if s != "" && !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	return out
}

// Split parses a comma-separated flag value into trimmed, non-empty items.
func Split(csv string) []string {
	var out []string
	for _, s := range strings.Split(csv, ",") {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	return out
}

// Missing lists every unmet rule, in the order the preset states them, so one
// run reports everything instead of one failure per attempt. A one-of group is
// named "a|b"; when more than one of it is set the entry says so, since
// "missing" would be wrong.
func Missing(f Fields, required []string, oneOf [][]string) []string {
	var out []string
	for _, name := range required {
		if isSet, ok := requirable[name]; ok && !isSet(f) {
			out = append(out, name)
		}
	}
	for _, group := range oneOf {
		var set []string
		for _, l := range group {
			if slices.Contains(f.Labels, l) {
				set = append(set, l)
			}
		}
		switch len(set) {
		case 1:
		case 0:
			out = append(out, strings.Join(group, "|"))
		default:
			out = append(out, fmt.Sprintf("%s (exactly one, got %s)", strings.Join(group, "|"), strings.Join(set, ",")))
		}
	}
	return out
}

// Validate checks one preset on its own, without Jira: the mistakes a config
// file can make that would otherwise only surface as a confusing create failure.
func (p Preset) Validate() error {
	for _, name := range p.Required {
		if _, ok := requirable[name]; !ok {
			return fmt.Errorf("required has unknown field %q (want one of %q)", name, RequirableNames())
		}
	}
	if p.Sprint == jirapkg.ActiveSprintSpec && p.Board == "" {
		return fmt.Errorf("sprint %q needs a board: it means the active sprint of that board", jirapkg.ActiveSprintSpec)
	}
	if p.StoryPoints != nil && *p.StoryPoints <= 0 {
		return fmt.Errorf("storyPoints must be positive")
	}
	for i, group := range p.RequireOneOfLabels {
		if len(group) < 2 {
			return fmt.Errorf("requireOneOfLabels[%d] needs at least two labels to choose between", i)
		}
		if slices.Contains(group, "") {
			return fmt.Errorf("requireOneOfLabels[%d] has an empty label", i)
		}
		if n := countIn(p.Labels, group); n > 1 {
			return fmt.Errorf("labels sets %d of requireOneOfLabels[%d] %q; exactly one is allowed", n, i, group)
		}
	}
	return nil
}

func countIn(labels, group []string) int {
	n := 0
	for _, l := range group {
		if slices.Contains(labels, l) {
			n++
		}
	}
	return n
}

// ToEdit is the follow-up Edit carrying every field Create has no slot for.
// Project, type and sprint are not here: Create takes those itself.
func ToEdit(f Fields) (jirapkg.Edit, bool) {
	var e jirapkg.Edit
	var hasAny bool
	set := func(dst **string, v string) {
		if v != "" {
			*dst = &v
			hasAny = true
		}
	}
	set(&e.Assignee, f.Assignee)
	set(&e.Priority, f.Priority)
	set(&e.Parent, f.Parent)
	set(&e.StoryPoints, f.StoryPoints)
	set(&e.Team, f.Team)
	set(&e.StartDate, f.StartDate)
	set(&e.TargetStart, f.TargetStart)
	set(&e.Due, f.Due)
	set(&e.Labels, strings.Join(f.Labels, ","))
	set(&e.FixVersions, strings.Join(f.FixVersions, ","))
	set(&e.Components, strings.Join(f.Components, ","))
	return e, hasAny
}

// ConfigPath picks the config file the CLI reads presets from: the same
// --config, then JIRA_DASH_CONFIG, then default location the dashboard uses
// (minus its per-repo override, which depends on the dashboard's cwd rules).
func ConfigPath(flagValue, env, home string) string {
	if flagValue != "" {
		return flagValue
	}
	if env != "" {
		return env
	}
	return filepath.Join(home, ".config", "jira-dash", "config.yml")
}

// LoadFile reads one named preset out of the dashboard's config file. It decodes
// leniently: the dashboard validates the whole file at startup, and the CLI has
// no business rejecting a config over a tab it never reads.
func LoadFile(path, name string) (Preset, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return Preset{}, fmt.Errorf("--preset %q: config not found: %s", name, path)
		}
		return Preset{}, err
	}
	var doc struct {
		CreatePresets map[string]Preset `yaml:"createPresets"`
	}
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		return Preset{}, fmt.Errorf("%s: %w", path, err)
	}
	p, ok := doc.CreatePresets[name]
	if !ok {
		return Preset{}, fmt.Errorf("%s: no createPresets entry named %q", path, name)
	}
	if err := p.Validate(); err != nil {
		return Preset{}, fmt.Errorf("%s: createPresets.%s: %w", path, name, err)
	}
	return p, nil
}
