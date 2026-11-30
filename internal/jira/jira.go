// Package jira reads one issue (summary and description) so it can serve as
// the prompt for the coding agent. It only reads, and only with credentials
// the person set in their own environment; tak never stores them.
package jira

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"
)

// Issue is the part of a ticket tak uses.
type Issue struct {
	Key, Summary, Description, URL string
}

var keyRe = regexp.MustCompile(`^[A-Z][A-Z0-9_]+-[0-9]+$`)

// Key returns the issue key in ref (PAY-42, or a link ending in /browse/PAY-42),
// and the site base URL when ref is a link.
func Key(ref string) (key, base string) {
	ref = strings.TrimSpace(ref)
	if u, err := url.Parse(ref); err == nil && u.Scheme != "" && u.Host != "" {
		parts := strings.Split(strings.Trim(u.Path, "/"), "/")
		for i := len(parts) - 1; i >= 0; i-- {
			if k := strings.ToUpper(parts[i]); keyRe.MatchString(k) {
				return k, u.Scheme + "://" + u.Host
			}
		}
		if k := strings.ToUpper(u.Query().Get("selectedIssue")); keyRe.MatchString(k) {
			return k, u.Scheme + "://" + u.Host
		}
		return "", ""
	}
	if k := strings.ToUpper(ref); keyRe.MatchString(k) {
		return k, ""
	}
	return "", ""
}

// ErrNoAccess explains how to let tak read tickets.
var ErrNoAccess = errors.New("tak cannot read Jira yet: set JIRA_URL (e.g. https://yourcompany.atlassian.net), JIRA_EMAIL and JIRA_API_TOKEN (create one at https://id.atlassian.com/manage-profile/security/api-tokens), or JIRA_PAT for Jira Server/Data Center")

// Fetch reads the issue named by ref using JIRA_URL, JIRA_EMAIL and
// JIRA_API_TOKEN (Jira Cloud) or JIRA_PAT (Server/Data Center).
func Fetch(ref string) (Issue, error) {
	key, base := Key(ref)
	if key == "" {
		return Issue{}, fmt.Errorf("%q is not a Jira issue key or link", ref)
	}
	if base == "" {
		base = strings.TrimSuffix(os.Getenv("JIRA_URL"), "/")
	}
	email, token, pat := os.Getenv("JIRA_EMAIL"), os.Getenv("JIRA_API_TOKEN"), os.Getenv("JIRA_PAT")
	if base == "" || (pat == "" && (email == "" || token == "")) {
		return Issue{Key: key}, ErrNoAccess
	}
	req, err := http.NewRequest("GET", base+"/rest/api/2/issue/"+url.PathEscape(key)+"?fields=summary,description", nil)
	if err != nil {
		return Issue{Key: key}, err
	}
	if pat != "" {
		req.Header.Set("Authorization", "Bearer "+pat)
	} else {
		req.SetBasicAuth(email, token)
	}
	req.Header.Set("Accept", "application/json")
	resp, err := (&http.Client{Timeout: 15 * time.Second}).Do(req)
	if err != nil {
		return Issue{Key: key}, fmt.Errorf("could not reach Jira: %w", err)
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusUnauthorized, http.StatusForbidden:
		return Issue{Key: key}, fmt.Errorf("Jira refused access to %s (HTTP %d); check JIRA_EMAIL and JIRA_API_TOKEN", key, resp.StatusCode)
	case http.StatusNotFound:
		return Issue{Key: key}, fmt.Errorf("Jira has no issue %s you can see", key)
	default:
		return Issue{Key: key}, fmt.Errorf("Jira answered HTTP %d for %s", resp.StatusCode, key)
	}
	var body struct {
		Fields struct {
			Summary     string `json:"summary"`
			Description string `json:"description"`
		} `json:"fields"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return Issue{Key: key}, fmt.Errorf("unexpected answer from Jira: %w", err)
	}
	return Issue{Key: key, Summary: body.Fields.Summary, Description: body.Fields.Description, URL: base + "/browse/" + key}, nil
}

// Prompt turns the issue into instructions for the coding agent.
func (i Issue) Prompt() string {
	p := "Implement Jira " + i.Key + ": " + i.Summary
	if d := strings.TrimSpace(i.Description); d != "" {
		p += ". Details from the ticket: " + d
	}
	return p
}
