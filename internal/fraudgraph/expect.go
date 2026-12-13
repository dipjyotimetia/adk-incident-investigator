package fraudgraph

import "github.com/dipjyoti-metia/incident-investigator/internal/synth"

// ExpectedRule is the rule the eval expects for a planted pattern.
func ExpectedRule(pattern string) map[string]any { return synth.ExpectedRule(pattern) }
