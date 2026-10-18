// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package main

import (
	"regexp/syntax"
	"strings"
	"unicode/utf8"
)

// requiredLiteral returns the longest literal every match of expr must
// contain, lowercased. A rule whose keyword is such a literal needs its
// regexp only near the literal's occurrences — the guard searches
// windows around them instead of the whole text. Empty when the
// expression has no literal in every match.
func requiredLiteral(expr string) string {
	re, err := syntax.Parse(expr, syntax.Perl)
	if err != nil {
		return ""
	}
	return strings.ToLower(required(re.Simplify()))
}

// required walks the parse tree: a concatenation needs every part, so
// its longest required piece counts (adjacent literals joined); an
// alternation needs only what all branches share, approximated here by
// a literal common to every branch.
func required(re *syntax.Regexp) string {
	switch re.Op {
	case syntax.OpLiteral:
		return string(re.Rune)
	case syntax.OpCapture:
		return required(re.Sub[0])
	case syntax.OpPlus:
		return required(re.Sub[0])
	case syntax.OpRepeat:
		if re.Min > 0 {
			return required(re.Sub[0])
		}
	case syntax.OpConcat:
		best, run := "", ""
		for _, sub := range re.Sub {
			if sub.Op == syntax.OpLiteral {
				run += string(sub.Rune)
				best = longer(best, run)
				continue
			}
			run = ""
			best = longer(best, required(sub))
		}
		return best
	case syntax.OpAlternate:
		// Every branch contains its own required literal, so every match
		// contains what those literals share.
		common := strings.ToLower(required(re.Sub[0]))
		for _, sub := range re.Sub[1:] {
			common = commonSubstring(common, strings.ToLower(required(sub)))
		}
		return common
	}
	return ""
}

// commonSubstring returns the longest string contained in both.
func commonSubstring(a, b string) string {
	best := ""
	for i := range a {
		for j := i + len(best) + 1; j <= len(a); j++ {
			if !strings.Contains(b, a[i:j]) {
				break
			}
			best = a[i:j]
		}
	}
	return best
}

// maxLen is the longest text expr can match, or -1 when unbounded.
func maxLen(expr string) int {
	re, err := syntax.Parse(expr, syntax.Perl)
	if err != nil {
		return -1
	}
	return longest(re.Simplify())
}

func longest(re *syntax.Regexp) int {
	switch re.Op {
	case syntax.OpLiteral:
		return len(string(re.Rune))
	case syntax.OpCharClass:
		return utf8.RuneLen(re.Rune[len(re.Rune)-1]) // the widest rune in the class
	case syntax.OpAnyChar, syntax.OpAnyCharNotNL:
		return utf8.UTFMax
	case syntax.OpCapture, syntax.OpQuest:
		return longest(re.Sub[0])
	case syntax.OpStar, syntax.OpPlus:
		return -1
	case syntax.OpRepeat:
		n := longest(re.Sub[0])
		if n < 0 || re.Max < 0 {
			return -1
		}
		return n * re.Max
	case syntax.OpConcat:
		total := 0
		for _, sub := range re.Sub {
			n := longest(sub)
			if n < 0 {
				return -1
			}
			total += n
		}
		return total
	case syntax.OpAlternate:
		most := 0
		for _, sub := range re.Sub {
			n := longest(sub)
			if n < 0 {
				return -1
			}
			most = max(most, n)
		}
		return most
	}
	return 0 // empty-width assertions
}

func longer(a, b string) string {
	if len(b) > len(a) {
		return b
	}
	return a
}
