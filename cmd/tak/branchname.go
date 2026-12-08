package main

import (
	"regexp"
	"sort"
	"strings"
)

// Standard branch-name prefixes, and common short forms that map to them.
var branchPrefixes = map[string]bool{"feature": true, "bugfix": true, "fix": true, "hotfix": true,
	"release": true, "chore": true, "docs": true, "refactor": true, "test": true}

var prefixAlias = map[string]string{"feat": "feature", "features": "feature", "bug": "bugfix", "bugs": "bugfix",
	"patch": "hotfix", "doc": "docs", "tests": "test", "refactoring": "refactor"}

var nonWord = regexp.MustCompile(`[^A-Za-z0-9]+`)

const maxBranchSlug = 50

// repoPrefix learns the repo's own convention: the most used prefix among its
// branches (before the first slash), or "" when none has one.
func repoPrefix(branches []string) string {
	n := map[string]int{}
	for _, b := range branches {
		if p, _, ok := strings.Cut(b, "/"); ok && p != "" {
			n[strings.ToLower(p)]++
		}
	}
	var ps []string
	for p := range n {
		ps = append(ps, p)
	}
	sort.Slice(ps, func(i, j int) bool { return n[ps[i]] > n[ps[j]] || n[ps[i]] == n[ps[j]] && ps[i] < ps[j] })
	if len(ps) > 0 {
		return ps[0]
	}
	return ""
}

// suggestBranch turns whatever was typed into a standard name: an allowed
// prefix (the repo's own when it has a convention), lowercase kebab-case
// with no spaces or special characters, a ticket id kept as typed (ABC-123),
// and a sensible length. It returns "" when nothing usable is left.
func suggestBranch(v string, existing []string) string {
	v = strings.TrimSpace(v)
	prefix, rest := "", v
	if p, r, ok := strings.Cut(v, "/"); ok {
		lp := strings.ToLower(strings.TrimSpace(p))
		switch {
		case branchPrefixes[lp] || repoHas(existing, lp):
			prefix, rest = lp, r
		case prefixAlias[lp] != "":
			prefix, rest = prefixAlias[lp], r
		}
	}
	if prefix == "" {
		if prefix = repoPrefix(existing); prefix == "" {
			prefix = "feature"
		}
	}
	words := strings.Fields(nonWord.ReplaceAllString(rest, " "))
	for i, w := range words {
		// keep a ticket id like ABC-123 as typed; lowercase everything else
		if i+1 < len(words) && len(w) >= 2 && w == strings.ToUpper(w) && isDigits(words[i+1]) && !isDigits(w) {
			continue
		}
		if isDigits(w) && i > 0 && words[i-1] == strings.ToUpper(words[i-1]) && !isDigits(words[i-1]) && len(words[i-1]) >= 2 {
			continue
		}
		words[i] = strings.ToLower(w)
	}
	slug := strings.Join(words, "-")
	if len(slug) > maxBranchSlug {
		slug = slug[:maxBranchSlug]
		if i := strings.LastIndex(slug, "-"); i > 10 {
			slug = slug[:i]
		}
		slug = strings.Trim(slug, "-")
	}
	if slug == "" {
		return ""
	}
	return prefix + "/" + slug
}

func repoHas(branches []string, prefix string) bool {
	for _, b := range branches {
		if p, _, ok := strings.Cut(b, "/"); ok && strings.EqualFold(p, prefix) {
			return true
		}
	}
	return false
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}
