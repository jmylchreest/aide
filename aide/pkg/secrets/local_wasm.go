//go:build wasm

package secrets

import (
	"github.com/praetorian-inc/titus"
	"github.com/praetorian-inc/titus/pkg/matcher"
)

func newLocalMatcher(rules []*titus.Rule, warn func(string, ...any)) (matcher.Matcher, error) {
	return matcher.NewRegexp(rules, 0, warn)
}
