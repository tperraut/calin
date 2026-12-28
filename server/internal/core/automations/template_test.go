package automations

import (
	"strings"
	"testing"
)

func TestPlaceholdersAreFilledAndSubstitutedTextStaysLiteral(t *testing.T) {
	v := Values{"2026-11-28", "12", "Login {{body}} fails", "Steps", "https://x/12", "octocat"}
	for _, r := range []struct {
		source string
		vars   Variables
		want   string
	}{
		{"Triage #{{number}} ({{ title }}) by {{author}} on {{date}}: {{url}}\n{{body}}", ItemVars, "Triage #12 (Login {{body}} fails) by octocat on 2026-11-28: https://x/12\nSteps"},
		{"No placeholder, } and { alone.", ScheduleVars, "No placeholder, } and { alone."}, {"{{date}}", ScheduleVars, "2026-11-28"},
	} {
		tmpl, err := ParseTemplate(r.source, r.vars)
		if err != nil || tmpl.Render(v) != r.want {
			t.Error(r, err)
		}
	}
}
func TestUnknownOrUnofferedPlaceholdersAndOpenBracesAreRefused(t *testing.T) {
	forty := "{{" + strings.Repeat("x", 38)
	for _, r := range []struct {
		source string
		vars   Variables
		want   string
	}{
		{"Hello {{name}}", ItemVars, "`{{name}}`, which this trigger does not offer"}, {"Fix {{title}}", ScheduleVars, "it offers {{date}})"}, {"{{}}", ItemVars, "`{{}}`"}, {"{{ Date }}", ItemVars, "`{{Date}}`"}, {"Start {{date", ScheduleVars, "`{{` is never closed in the prompt: `{{date`"}, {forty, ScheduleVars, "`" + forty + "`"}, {forty + "y", ScheduleVars, "`" + forty + "...`"}, {"{{x}}", ItemVars, "{{date}}, {{number}}, {{title}}, {{body}}, {{url}}, {{author}}"},
	} {
		if _, err := ParseTemplate(r.source, r.vars); err == nil || !strings.Contains(err.Error(), r.want) {
			t.Error(r, err)
		}
	}
}
