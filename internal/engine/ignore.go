package engine

import (
	"path"
	"strings"
)

// DefaultIgnoreRules returns the standard NAS and engine-internal exclusion rules.
func DefaultIgnoreRules() []string {
	return []string{
		".DS_Store",
		"@eaDir",
		"#recycle",
		".@#local/",
		".xdl-tmp/",
		".opensync.tmp.*",
		".opensync_trash/",
	}
}

type ignoreRule struct {
	raw           string
	position      int
	pattern       string
	negated       bool
	dirOnly       bool
	anchored      bool
	hasGlob       bool
	hasDoubleStar bool
	patSegs       []string
	literalPrefix string
	prefixIsGlob  bool
}

// IgnoreMatcher evaluates gitignore-style glob patterns against POSIX relative paths.
type IgnoreMatcher struct {
	rules              []ignoreRule
	nonExtRules        []int                  // indices into rules excluding pure basename extension rules
	extRulesCI         map[string]*ignoreRule // lowercase ".ext" -> highest-position case-insensitive ext rule
	extRulesCS         map[string]*ignoreRule // exact ".ext" -> highest-position case-sensitive ext rule
	hasNegatedAnchored bool
	maxNegatedPos      int
}

// parsePureExtensionPattern recognizes non-anchored, non-dirOnly, non-negated
// extension globs such as "*.tmp" or "*.[jJ][pP][gG]" so they can be matched in O(1).
func parsePureExtensionPattern(pattern string) (ext string, caseInsensitive bool, ok bool) {
	if len(pattern) < 3 || pattern[0] != '*' || pattern[1] != '.' {
		return "", false, false
	}
	rest := pattern[2:]
	if !strings.ContainsAny(rest, "*?[") {
		return "." + rest, false, true
	}
	var b strings.Builder
	b.Grow(len(rest) + 1)
	b.WriteByte('.')
	hasPair := false
	for i := 0; i < len(rest); {
		ch := rest[i]
		if ch == '*' || ch == '?' {
			return "", false, false
		}
		if ch == '[' {
			// Match strictly [aA] or [Aa] single ASCII letter pairs.
			if i+3 >= len(rest) || rest[i+3] != ']' {
				return "", false, false
			}
			c1, c2 := rest[i+1], rest[i+2]
			l1, l2 := toLowerASCIIByte(c1), toLowerASCIIByte(c2)
			if l1 < 'a' || l1 > 'z' || l1 != l2 || c1 == c2 {
				return "", false, false
			}
			b.WriteByte(l1)
			hasPair = true
			i += 4
			continue
		}
		b.WriteByte(toLowerASCIIByte(ch))
		i++
	}
	if !hasPair {
		return "", false, false
	}
	return b.String(), true, true
}

func toLowerASCIIByte(c byte) byte {
	if c >= 'A' && c <= 'Z' {
		return c + ('a' - 'A')
	}
	return c
}

func toLowerASCII(s string) string {
	for i := 0; i < len(s); i++ {
		if s[i] >= 'A' && s[i] <= 'Z' {
			var b strings.Builder
			b.Grow(len(s))
			b.WriteString(s[:i])
			for j := i; j < len(s); j++ {
				b.WriteByte(toLowerASCIIByte(s[j]))
			}
			return b.String()
		}
	}
	return s
}

// NewIgnoreMatcher compiles a slice of gitignore-style pattern strings.
// Patterns may be:
//   - exact basenames (e.g. ".DS_Store", "@eaDir", "#recycle")
//   - basename globs (e.g. "*.tmp", ".opensync.tmp.*")
//   - path prefixes / anchored paths (e.g. "docs/drafts", "/root.log", "build/*.o")
//   - directory-only rules ending in "/" (e.g. ".opensync_trash/", "node_modules/")
//   - double-star recursive globs (e.g. "**/cache/*.bin")
//   - negated rules prefixed with "!" (e.g. "!important.log")
func NewIgnoreMatcher(patterns []string) *IgnoreMatcher {
	rules := make([]ignoreRule, 0, len(patterns))
	var hasNegatedAnchored bool
	var maxNegatedPos int
	for index, raw := range patterns {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		// Only treat "# " (hash followed by space) or bare "#" as comments so
		// literal NAS folder names like "#recycle" remain active rules.
		if line == "#" || strings.HasPrefix(line, "# ") {
			continue
		}

		r := ignoreRule{raw: raw, position: index + 1}
		if strings.HasPrefix(line, `\#`) || strings.HasPrefix(line, `\!`) {
			line = line[1:]
		} else if strings.HasPrefix(line, "!") {
			r.negated = true
			line = line[1:]
		}

		line = strings.ReplaceAll(line, "\\", "/")
		if strings.HasSuffix(line, "/") {
			r.dirOnly = true
			line = strings.TrimRight(line, "/")
		}
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "/") {
			r.anchored = true
			line = strings.TrimLeft(line, "/")
		} else if strings.Contains(line, "/") {
			r.anchored = true
		}

		r.pattern = line
		r.hasGlob = strings.ContainsAny(line, "*?[")
		r.hasDoubleStar = strings.Contains(line, "**")
		if r.anchored {
			segs := strings.Split(line, "/")
			if r.hasDoubleStar {
				// Collapse consecutive "**" segments once at compile time.
				collapsed := make([]string, 0, len(segs))
				for _, seg := range segs {
					if seg == "**" && len(collapsed) > 0 && collapsed[len(collapsed)-1] == "**" {
						continue
					}
					collapsed = append(collapsed, seg)
				}
				r.patSegs = collapsed
			} else {
				r.patSegs = segs
			}
		}
		if r.negated && r.anchored {
			hasNegatedAnchored = true
			if r.position > maxNegatedPos {
				maxNegatedPos = r.position
			}
			if i := strings.IndexAny(line, "*?["); i >= 0 {
				r.literalPrefix = line[:i]
				r.prefixIsGlob = true
			} else {
				r.literalPrefix = line
			}
		}
		rules = append(rules, r)
	}
	m := &IgnoreMatcher{
		rules:              rules,
		hasNegatedAnchored: hasNegatedAnchored,
		maxNegatedPos:      maxNegatedPos,
	}
	m.nonExtRules = make([]int, 0, len(rules))
	for i := range m.rules {
		r := &m.rules[i]
		if !r.anchored && !r.dirOnly && !r.negated && r.hasGlob {
			if ext, ci, ok := parsePureExtensionPattern(r.pattern); ok {
				if ci {
					if m.extRulesCI == nil {
						m.extRulesCI = make(map[string]*ignoreRule)
					}
					m.extRulesCI[ext] = r
				} else {
					if m.extRulesCS == nil {
						m.extRulesCS = make(map[string]*ignoreRule)
					}
					m.extRulesCS[ext] = r
				}
				continue
			}
		}
		m.nonExtRules = append(m.nonExtRules, i)
	}
	return m
}

// Empty reports whether the matcher has no active rules.
func (m *IgnoreMatcher) Empty() bool {
	return m == nil || len(m.rules) == 0
}

// skipScan keeps excluded folders traversable when a later rule explicitly
// includes a descendant. Match still excludes the folder itself.
func (m *IgnoreMatcher) skipScan(rel string, isDir bool) bool {
	matched, matchedPath := m.matchRule(rel, isDir)
	if matched == nil || matched.negated {
		return false
	}
	if !isDir {
		return true
	}
	return m.shouldSkipDir(matchedPath, matched, NormalizeRelPath(rel))
}

func (m *IgnoreMatcher) shouldSkipDir(_ string, matched *ignoreRule, normRel string) bool {
	if !m.hasNegatedAnchored || matched.position >= m.maxNegatedPos {
		return true
	}
	prefix := normRel + "/"
	relSegs := strings.Count(normRel, "/") + 1
	for i := range m.rules {
		rule := &m.rules[i]
		if !rule.negated || rule.position <= matched.position || !rule.anchored {
			continue
		}
		if !rule.hasDoubleStar && relSegs >= len(rule.patSegs) {
			continue
		}
		if rule.prefixIsGlob && strings.HasPrefix(prefix, rule.literalPrefix) {
			return false
		}
		if strings.HasPrefix(rule.literalPrefix, prefix) {
			return false
		}
	}
	return true
}

// hasSkippedAncestor reports in a single O(depth) pass whether any strict
// ancestor directory of relPath would be skipped by skipScan.
func (m *IgnoreMatcher) hasSkippedAncestor(relPath string) bool {
	if m.Empty() {
		return false
	}
	p := NormalizeRelPath(relPath)
	if p == "" {
		return false
	}
	var matched *ignoreRule
	for i := 0; i < len(p); i++ {
		if p[i] == '/' {
			dir := p[:i]
			if rule := m.matchSingle(dir, true, matched); rule != nil && (matched == nil || rule.position > matched.position) {
				matched = rule
			}
			if matched != nil && !matched.negated && m.shouldSkipDir(dir, matched, dir) {
				return true
			}
		}
	}
	return false
}

// Match uses the last matching rule across the path and its parent folders.
func (m *IgnoreMatcher) Match(relPath string, isDir bool) bool {
	rule, _ := m.matchRule(relPath, isDir)
	return rule != nil && !rule.negated
}

func (m *IgnoreMatcher) matchRule(relPath string, isDir bool) (*ignoreRule, string) {
	if m.Empty() {
		return nil, ""
	}
	p := NormalizeRelPath(relPath)
	if p == "" {
		return nil, ""
	}

	var matched *ignoreRule
	matchedPath := p
	// Apply ancestor rules before the path's own rules. A later negated rule
	// can therefore re-include a file below an ignored directory.
	for i := 0; i < len(p); i++ {
		if p[i] == '/' {
			if rule := m.matchSingle(p[:i], true, matched); rule != nil && (matched == nil || rule.position > matched.position) {
				matched = rule
				matchedPath = p[:i]
			}
		}
	}
	if rule := m.matchSingle(p, isDir, matched); rule != nil && (matched == nil || rule.position > matched.position) {
		matched = rule
		matchedPath = p
	}
	return matched, matchedPath
}

func (m *IgnoreMatcher) matchSingle(p string, isDir bool, parent *ignoreRule) *ignoreRule {
	base := path.Base(p)

	var bestExt *ignoreRule
	if len(m.extRulesCI) > 0 || len(m.extRulesCS) > 0 {
		if dot := strings.LastIndexByte(base, '.'); dot >= 0 {
			ext := base[dot:]
			if len(m.extRulesCS) > 0 {
				if r := m.extRulesCS[ext]; r != nil {
					bestExt = r
				}
			}
			if len(m.extRulesCI) > 0 {
				if r := m.extRulesCI[toLowerASCII(ext)]; r != nil && (bestExt == nil || r.position > bestExt.position) {
					bestExt = r
				}
			}
		}
	}

	minPos := 0
	if bestExt != nil {
		minPos = bestExt.position
	}

	for idx := len(m.nonExtRules) - 1; idx >= 0; idx-- {
		r := &m.rules[m.nonExtRules[idx]]
		if r.position < minPos {
			break
		}
		// Only explicit paths reopen excluded directories during a scan.
		if r.negated && !r.anchored && parent != nil && !parent.negated {
			continue
		}
		if r.dirOnly && !isDir {
			continue
		}
		var matched bool
		if r.anchored {
			if !r.hasGlob {
				matched = r.pattern == p
			} else if !r.hasDoubleStar {
				ok, err := path.Match(r.pattern, p)
				if err != nil {
					matched = r.pattern == p
				} else {
					matched = ok
				}
			} else {
				matched = matchSegsDP(r.patSegs, strings.Split(p, "/"))
			}
		} else if !r.hasGlob {
			matched = r.pattern == base
		} else {
			matched = matchGlobSegment(r.pattern, base)
		}
		if matched {
			return r
		}
	}
	return bestExt
}

// matchGlobSegment matches a single path segment against a glob pattern (*, ?, [...]).
func matchGlobSegment(pattern, name string) bool {
	ok, err := path.Match(pattern, name)
	if err != nil {
		return pattern == name
	}
	return ok
}

// matchSegsDP matches pre-split pattern segments (which may include "**")
// against path segments in O(P*S) time and O(S) space without recursion.
func matchSegsDP(patSegs, pathSegs []string) bool {
	pLen, sLen := len(patSegs), len(pathSegs)
	prev := make([]bool, sLen+1)
	curr := make([]bool, sLen+1)
	prev[0] = true
	for i := 0; i < pLen; i++ {
		pat := patSegs[i]
		if pat == "**" {
			curr[0] = prev[0]
			for j := 1; j <= sLen; j++ {
				curr[j] = prev[j] || curr[j-1]
			}
		} else {
			curr[0] = false
			for j := 1; j <= sLen; j++ {
				curr[j] = prev[j-1] && matchGlobSegment(pat, pathSegs[j-1])
			}
		}
		prev, curr = curr, prev
	}
	return prev[sLen]
}
