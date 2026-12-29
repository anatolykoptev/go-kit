package typst

import (
	"regexp"
	"testing"
)

// Mutation: putting weight: "semibold" back into any theme preamble makes this fail by assertion.

// ibmPlexSansWeights is the set of weight values the shipped IBM Plex Sans
// family resolves to a real face. Source: the measurement in issue #254 — the
// family exposes 100/200/300/400/700, and the words thin/extralight/light/
// regular/bold map onto them. "medium" (500) and "semibold" (600) do NOT:
// typst carries those as separate families (IBM Plex Sans Medm / SmBld), so a
// request for either on the plain family silently resolves to Regular or Bold
// by nearest-weight — no warning, no error, output that looks deliberate.
var ibmPlexSansWeights = map[string]bool{
	"thin":       true, // 100
	"extralight": true, // 200
	"light":      true, // 300
	"regular":    true, // 400
	"bold":       true, // 700
	"100":        true,
	"200":        true,
	"300":        true,
	"400":        true,
	"700":        true,
}

var weightRe = regexp.MustCompile(`weight:\s*"?([a-zA-Z0-9]+)"?`)

// Every registered theme preamble must ask only for weights the shipped IBM
// Plex Sans family actually carries. Silent failure guarded: a consumer that
// re-syncs a preamble from a copy reintroducing "semibold" renders Bold with
// no signal anywhere — no test, metric or warning ever sees the substitution.
//
// The enumeration is the real registry — the same map LookupTheme and
// resolveTypstTheme read — rather than a hand-written list of theme names, so
// a theme added later is covered without this test being touched.
func TestThemes_WeightsExistInShippedFamily(t *testing.T) {
	themeMu.RLock()
	defer themeMu.RUnlock()

	if len(themeReg) == 0 {
		t.Fatal("theme registry is empty; init() registrations missing")
	}
	for name, th := range themeReg {
		for _, m := range weightRe.FindAllStringSubmatch(th.Preamble, -1) {
			if !ibmPlexSansWeights[m[1]] {
				t.Errorf("theme %q asks for weight %q, which IBM Plex Sans does not ship "+
					"(family exposes 100/200/300/400/700; 500/600 are separate families and "+
					"resolve silently by nearest-weight — see issue #254)", name, m[1])
			}
		}
	}
}
