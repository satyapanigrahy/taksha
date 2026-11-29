// Package naming suggests service and branch names from a plain-language prompt,
// so the guided `tak` flow can offer sensible defaults the user only confirms.
package naming

import (
	"regexp"
	"strings"
)

var wordRe = regexp.MustCompile(`[a-z0-9]+`)

// filler words carry no meaning in a name.
var filler = set("a an the to for of and or with that which who in on at by as from into onto this these those " +
	"it its is are be been should must can could would will shall please i we you me my our your us " +
	"so all any some each every also just only very new simple basic small little quick " +
	"rest restful crud http json spring boot java go golang python node js typescript " +
	"using use uses via based where when then than")

// verbs that open a prompt but are not part of a name.
var verbs = set("build create make write add implement develop generate scaffold set setup " +
	"want need like give provide expose return returns manage manages managing handle handles " +
	"store stores storing support supports change update fix refactor improve")

// kinds name what is being built; the first one found becomes the suffix.
var kinds = map[string]string{"service": "service", "microservice": "service", "api": "api", "app": "app",
	"backend": "service", "server": "service", "worker": "worker", "gateway": "gateway"}

func set(s string) map[string]bool {
	m := map[string]bool{}
	for _, w := range strings.Fields(s) {
		m[w] = true
	}
	return m
}

func words(s string) []string { return wordRe.FindAllString(strings.ToLower(s), -1) }

func meaningful(w string) bool { return !filler[w] && !verbs[w] && kinds[w] == "" }

// Service suggests a one-word service name such as "employee-service" from a
// prompt like "Build an employee service that stores leave requests".
// It returns "" when the prompt gives nothing to go on.
func Service(prompt string) string {
	ws := words(prompt)
	for i, w := range ws {
		kind := kinds[w]
		if kind == "" {
			continue
		}
		// Take up to two meaningful words right before the kind: "employee service".
		var before []string
		for j := i - 1; j >= 0 && len(before) < 2 && meaningful(ws[j]); j-- {
			before = append([]string{ws[j]}, before...)
		}
		if len(before) == 0 {
			before = firstMeaningful(ws, 2)
		}
		if len(before) == 0 {
			return ""
		}
		return clip(strings.Join(append(before, kind), "-"), 30)
	}
	if m := firstMeaningful(ws, 2); len(m) > 0 {
		return clip(strings.Join(append(m, "service"), "-"), 30)
	}
	return ""
}

// Branch suggests feature/<ticket>-<words> from a prompt, keeping up to five
// meaningful words and cutting at a word boundary.
func Branch(ticket, prompt string) string {
	var keep []string
	for _, w := range words(prompt) {
		if filler[w] {
			continue
		}
		keep = append(keep, w)
		if len(keep) == 5 {
			break
		}
	}
	slug := clip(strings.Join(keep, "-"), 40)
	t := strings.Join(words(ticket), "-")
	switch {
	case t != "" && slug != "":
		return "feature/" + t + "-" + slug
	case t != "":
		return "feature/" + t
	case slug != "":
		return "feature/" + slug
	}
	return ""
}

func firstMeaningful(ws []string, n int) []string {
	var out []string
	for _, w := range ws {
		if meaningful(w) {
			out = append(out, w)
			if len(out) == n {
				break
			}
		}
	}
	return out
}

// clip shortens a dash-joined name to at most max bytes, at a dash.
func clip(s string, max int) string {
	if len(s) <= max {
		return s
	}
	s = s[:max]
	if i := strings.LastIndex(s, "-"); i > 0 {
		s = s[:i]
	}
	return strings.Trim(s, "-")
}
