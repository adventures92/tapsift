package logcat

import (
	"fmt"
	"regexp"
	"strings"
)

type Filter struct {
	MinPriority Priority
	Tags        []string
	Text        string
	Regex       string
}

type Matcher struct {
	minRank int
	tags    map[string]struct{}
	text    string
	regex   *regexp.Regexp
}

func (f Filter) Compile() (Matcher, error) {
	m := Matcher{text: strings.ToLower(f.Text)}
	if f.MinPriority != "" {
		priority, err := ParsePriority(string(f.MinPriority))
		if err != nil {
			return Matcher{}, err
		}
		m.minRank = priority.rank()
	}
	for _, tag := range f.Tags {
		tag = strings.TrimSpace(tag)
		if tag == "" {
			continue
		}
		if m.tags == nil {
			m.tags = make(map[string]struct{})
		}
		m.tags[tag] = struct{}{}
	}
	if f.Regex != "" {
		compiled, err := regexp.Compile(f.Regex)
		if err != nil {
			return Matcher{}, fmt.Errorf("invalid log regex: %w", err)
		}
		m.regex = compiled
	}
	return m, nil
}

func (m Matcher) Match(event Event) bool {
	if event.Priority.rank() < m.minRank {
		return false
	}
	if len(m.tags) != 0 {
		if _, matches := m.tags[event.Tag]; !matches {
			return false
		}
	}
	if m.text != "" && !strings.Contains(strings.ToLower(event.Message), m.text) &&
		!strings.Contains(strings.ToLower(event.Tag), m.text) {
		return false
	}
	return m.regex == nil || m.regex.MatchString(event.Message) || m.regex.MatchString(event.Tag)
}
