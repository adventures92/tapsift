package logcat

import "sort"

type Summary struct {
	Total      int              `json:"total"`
	Unparsed   int              `json:"unparsed"`
	Truncated  int              `json:"truncated"`
	ByPriority map[Priority]int `json:"by_priority"`
	ByTag      map[string]int   `json:"by_tag"`
	Errors     []ErrorGroup     `json:"errors"`
}

type ErrorGroup struct {
	Priority Priority `json:"priority"`
	Tag      string   `json:"tag"`
	Message  string   `json:"message"`
	Count    int      `json:"count"`
	First    string   `json:"first"`
	Last     string   `json:"last"`
}

func Summarize(events []Event) Summary {
	result := Summary{
		Total:      len(events),
		ByPriority: make(map[Priority]int),
		ByTag:      make(map[string]int),
		Errors:     []ErrorGroup{},
	}
	type signature struct {
		priority Priority
		tag      string
		message  string
	}
	indices := make(map[signature]int)
	for _, event := range events {
		if event.Truncated {
			result.Truncated++
		}
		if event.Priority == "" {
			result.Unparsed++
			continue
		}
		result.ByPriority[event.Priority]++
		result.ByTag[event.Tag]++
		if event.Priority.rank() < Error.rank() {
			continue
		}
		key := signature{event.Priority, event.Tag, event.Message}
		index, found := indices[key]
		if !found {
			index = len(result.Errors)
			indices[key] = index
			result.Errors = append(result.Errors, ErrorGroup{
				Priority: event.Priority,
				Tag:      event.Tag,
				Message:  event.Message,
				First:    event.Timestamp,
			})
		}
		result.Errors[index].Count++
		result.Errors[index].Last = event.Timestamp
	}
	sort.Slice(result.Errors, func(i, j int) bool {
		left, right := result.Errors[i], result.Errors[j]
		if left.Count != right.Count {
			return left.Count > right.Count
		}
		if left.Tag != right.Tag {
			return left.Tag < right.Tag
		}
		if left.Message != right.Message {
			return left.Message < right.Message
		}
		return left.Priority < right.Priority
	})
	return result
}
