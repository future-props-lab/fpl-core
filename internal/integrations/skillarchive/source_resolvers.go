package skillarchive

import (
	_ "embed"
	"encoding/json"
	"regexp"
	"sync"
)

//go:embed source-resolvers.json
var sourceResolvers []byte

type scalarRule struct {
	Tag      string `json:"tag"`
	Pattern  string `json:"pattern"`
	compiled *regexp.Regexp
}

var scalarRules = sync.OnceValues(func() ([]scalarRule, error) {
	var rules []scalarRule
	if err := json.Unmarshal(sourceResolvers, &rules); err != nil {
		return nil, err
	}
	for i := range rules {
		var err error
		rules[i].compiled, err = regexp.Compile(rules[i].Pattern)
		if err != nil {
			return nil, err
		}
	}
	return rules, nil
})

func sourceTag(value string) (string, error) {
	rules, err := scalarRules()
	if err != nil {
		return "", err
	}
	for _, rule := range rules {
		if rule.compiled.MatchString(value) {
			return rule.Tag, nil
		}
	}
	return "!!str", nil
}
