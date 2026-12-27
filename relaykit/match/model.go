// Package match evaluates model filters shared by relay routes and the host.
// Callers decide which model name to use and what an empty filter means.
package match

import (
	"errors"
	"slices"
	"strings"
	"sync"

	"github.com/MoeForge/moego/regexp"
)

// Mode describes how a configured value is interpreted. Only ModelRule
// recognizes the re: prefix. Other modes use the pattern as supplied.
type Mode string

const (
	ModelRule Mode = "model_rule"
	Exact     Mode = "full"
	Prefix    Mode = "prefix"
	Contains  Mode = "contains"
	Suffix    Mode = "suffix"
	Regex     Mode = "regex"
)

// ErrEmptyRegex distinguishes a bare re: marker from a malformed expression.
var ErrEmptyRegex = errors.New("pattern is empty")

const modelRegexPrefix = "re:"

// IsModelRegex reports whether a model rule uses the reserved expression prefix.
func IsModelRegex(rule string) bool {
	return strings.HasPrefix(rule, modelRegexPrefix)
}

// LiteralModelRule preserves a literal name when importing exact-only lists.
func LiteralModelRule(name string) string {
	if !IsModelRegex(name) {
		return name
	}
	return modelRegexPrefix + "^" + regexp.QuoteMeta(name) + "$"
}

// ValidateModelRule checks a single exact name or re: expression at save time.
// Empty entries, length limits and duplicates belong to the enclosing list.
func ValidateModelRule(rule string) error {
	_, err := modelRegex(rule)
	return err
}

// A nil expression without an error denotes an exact name.
func modelRegex(rule string) (*regexp.Regexp, error) {
	pattern, ok := strings.CutPrefix(rule, modelRegexPrefix)
	if !ok {
		return nil, nil
	}
	if pattern == "" {
		return nil, ErrEmptyRegex
	}
	return CompileRegex(pattern)
}

// Match is case-sensitive unless a regular expression specifies otherwise.
// An invalid expression never matches, including in unvalidated settings.
func (mode Mode) Match(value, pattern string) bool {
	switch mode {
	case ModelRule:
		re, err := modelRegex(pattern)
		if err != nil {
			return false
		}
		if re == nil {
			return value == pattern
		}
		return re.MatchString(value)
	case Exact:
		return value == pattern
	case Prefix:
		return strings.HasPrefix(value, pattern)
	case Contains:
		return strings.Contains(value, pattern)
	case Suffix:
		return strings.HasSuffix(value, pattern)
	case Regex:
		re, err := CompileRegex(pattern)
		return err == nil && re.MatchString(value)
	default:
		return false
	}
}

// Any checks a non-empty value against a list, ignoring blank entries.
// An empty list has no match. Callers opt into a catch-all explicitly.
func (mode Mode) Any(value string, patterns []string) bool {
	if value == "" {
		return false
	}
	if mode == Exact {
		return slices.Contains(patterns, value)
	}
	for _, pattern := range patterns {
		if pattern != "" && mode.Match(value, pattern) {
			return true
		}
	}
	return false
}

type compiledRegex struct {
	re  *regexp.Regexp
	err error
}

var regexCache = struct {
	sync.RWMutex
	entries map[string]compiledRegex
	keys    [1024]string
	next    int
}{entries: make(map[string]compiledRegex)}

// CompileRegex shares compiled expressions and failed compilations across
// request stages. Callers must treat the returned expression as read-only.
func CompileRegex(pattern string) (*regexp.Regexp, error) {
	regexCache.RLock()
	entry, ok := regexCache.entries[pattern]
	regexCache.RUnlock()
	if ok {
		return entry.re, entry.err
	}

	// Compile outside the lock so unrelated requests can keep matching.
	pattern = strings.Clone(pattern)
	re, err := regexp.Compile(pattern)
	regexCache.Lock()
	defer regexCache.Unlock()
	if existing, ok := regexCache.entries[pattern]; ok {
		return existing.re, existing.err
	}
	// Evict the oldest entry across settings changes and plugin reloads.
	if len(regexCache.entries) == len(regexCache.keys) {
		delete(regexCache.entries, regexCache.keys[regexCache.next])
	}
	regexCache.keys[regexCache.next] = pattern
	regexCache.next = (regexCache.next + 1) % len(regexCache.keys)
	regexCache.entries[pattern] = compiledRegex{re: re, err: err}
	return re, err
}
