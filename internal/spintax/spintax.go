package spintax

import (
	"math/rand"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var rng = rand.New(rand.NewSource(time.Now().UnixNano()))

// mergeField matches {{field}} merge placeholders, which are not spintax.
var mergeField = regexp.MustCompile(`\{\{[^{}]*\}\}`)

// Expand replaces nested {a|b|c} spintax with one random choice per group.
// {{merge_field}} placeholders pass through untouched, including inside a
// spintax option, so personalisation can run before or after expansion.
func Expand(s string) string {
	var saved []string
	s = mergeField.ReplaceAllStringFunc(s, func(m string) string {
		saved = append(saved, m)
		return "\x00" + strconv.Itoa(len(saved)-1) + "\x00"
	})
	const maxPasses = 32
	for i := 0; i < maxPasses; i++ {
		start := strings.LastIndex(s, "{")
		if start < 0 {
			break
		}
		end := strings.Index(s[start:], "}")
		if end < 0 {
			break
		}
		end += start
		inner := s[start+1 : end]
		opts := strings.Split(inner, "|")
		pick := opts[0]
		if len(opts) > 1 {
			pick = opts[rng.Intn(len(opts))]
		}
		s = s[:start] + pick + s[end+1:]
	}
	for i, m := range saved {
		s = strings.Replace(s, "\x00"+strconv.Itoa(i)+"\x00", m, 1)
	}
	return s
}
