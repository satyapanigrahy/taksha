// Package catalog lists the integrations a Spring Boot service can make to
// existing cloud resources (AWS, Azure, Google Cloud) and the questions tak
// asks for each. The data lives in catalog.json so it can be edited without
// touching Go code. Tak asks for where a secret is kept, never its value.
package catalog

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"sort"
)

//go:embed catalog.json
var raw []byte

// Cloud is one cloud tak can talk about. Status is "first" or "later".
type Cloud struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Status string `json:"status"`
}

// Question is one thing tak asks the person.
type Question struct {
	ID      string            `json:"id"`
	Ask     string            `json:"ask"`
	Type    string            `json:"type"` // text, number, choice, yesno
	Options []string          `json:"options,omitempty"`
	Default any               `json:"default,omitempty"`
	Hint    string            `json:"hint,omitempty"`
	When    map[string]string `json:"when,omitempty"` // ask only if these answers match
}

// Auth is one way the service can sign in to the resource.
type Auth struct {
	ID          string `json:"id"`
	Label       string `json:"label"`
	Recommended bool   `json:"recommended"`
	Note        string `json:"note,omitempty"`
}

// Spring is what the Spring Boot app needs.
type Spring struct {
	Dependencies []string          `json:"dependencies"`
	Properties   map[string]string `json:"properties"`
}

// Integration is one kind of connection.
type Integration struct {
	ID          string   `json:"id"`
	Cloud       string   `json:"cloud"`
	Name        string   `json:"name"`
	Category    string   `json:"category"`
	Plain       string   `json:"plain"`
	Spring      Spring   `json:"spring"`
	Auth        []Auth   `json:"auth"`
	Questions   []string `json:"questions"` // ids from the shared question list
	Env         []string `json:"env,omitempty"`
	Permissions []string `json:"permissions,omitempty"`
	Note        string   `json:"note,omitempty"`
}

// Catalog is the whole file.
type Catalog struct {
	Version      int           `json:"version"`
	Note         string        `json:"note"`
	Clouds       []Cloud       `json:"clouds"`
	Questions    []Question    `json:"questions"`
	Integrations []Integration `json:"integrations"`
	// Help tells the person where to find the answer to each question.
	// Per question, the most specific key wins: integration id, then
	// "cloud/category", then cloud, then "any".
	Help map[string]map[string]string `json:"help"`
}

// Load parses and checks the embedded catalog.
func Load() (*Catalog, error) { return parse(raw) }

func parse(b []byte) (*Catalog, error) {
	var c Catalog
	if err := json.Unmarshal(b, &c); err != nil {
		return nil, err
	}
	return &c, c.Validate()
}

// Validate checks the catalog is consistent.
func (c *Catalog) Validate() error {
	clouds := map[string]bool{}
	for _, cl := range c.Clouds {
		clouds[cl.ID] = true
	}
	qs := map[string]bool{}
	for _, q := range c.Questions {
		if q.ID == "" || q.Ask == "" || qs[q.ID] {
			return fmt.Errorf("bad or duplicate question %q", q.ID)
		}
		if q.Type == "choice" && len(q.Options) == 0 {
			return fmt.Errorf("question %q is a choice without options", q.ID)
		}
		qs[q.ID] = true
	}
	seen := map[string]bool{}
	for _, in := range c.Integrations {
		switch {
		case in.ID == "" || seen[in.ID]:
			return fmt.Errorf("bad or duplicate integration %q", in.ID)
		case !clouds[in.Cloud]:
			return fmt.Errorf("%s: unknown cloud %q", in.ID, in.Cloud)
		case len(in.Spring.Dependencies) == 0:
			return fmt.Errorf("%s: no Spring dependencies", in.ID)
		case len(in.Auth) == 0:
			return fmt.Errorf("%s: no sign-in options", in.ID)
		}
		seen[in.ID] = true
		for _, id := range in.Questions {
			if !qs[id] {
				return fmt.Errorf("%s: unknown question %q", in.ID, id)
			}
		}
	}
	for _, q := range c.Questions {
		for k := range q.When {
			if !qs[k] {
				return fmt.Errorf("question %q depends on unknown question %q", q.ID, k)
			}
		}
	}
	for id := range c.Help {
		if !qs[id] {
			return fmt.Errorf("help for unknown question %q", id)
		}
	}
	for _, in := range c.Integrations {
		for _, id := range in.Questions {
			if c.HelpFor(id, in) == "" {
				return fmt.Errorf("%s: no help for question %q", in.ID, id)
			}
		}
	}
	return nil
}

// HelpFor says where the person finds the answer to a question for this
// integration, e.g. which console page shows the endpoint.
func (c *Catalog) HelpFor(question string, in Integration) string {
	h := c.Help[question]
	for _, k := range []string{in.ID, in.Cloud + "/" + in.Category, in.Cloud, "any"} {
		if t := h[k]; t != "" {
			return t
		}
	}
	return ""
}

// For returns the integrations for one cloud, sorted by category then name.
func (c *Catalog) For(cloud string) []Integration {
	var out []Integration
	for _, in := range c.Integrations {
		if in.Cloud == cloud {
			out = append(out, in)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Category != out[j].Category {
			return out[i].Category < out[j].Category
		}
		return out[i].Name < out[j].Name
	})
	return out
}

// Find returns one integration by id.
func (c *Catalog) Find(id string) (Integration, bool) {
	for _, in := range c.Integrations {
		if in.ID == id {
			return in, true
		}
	}
	return Integration{}, false
}

// QuestionsFor returns the questions to ask for an integration, in order.
func (c *Catalog) QuestionsFor(in Integration) []Question {
	byID := map[string]Question{}
	for _, q := range c.Questions {
		byID[q.ID] = q
	}
	var out []Question
	for _, id := range in.Questions {
		out = append(out, byID[id])
	}
	return out
}
