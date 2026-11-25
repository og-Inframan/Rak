package store

import (
	"crypto/rand"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// MaxSlugBase is the longest the part of a slug made from a project's name
// may be. A slug is that part, a hyphen and SlugSuffixLen random characters:
// at most 36 characters, which fits a repository's, an Inframan
// application's and a namespace's name (a DNS label of 63), and leaves room
// for the service names an automatic address puts before it.
const (
	MaxSlugBase   = 30
	SlugSuffixLen = 5
)

// letters an accent's removal does not reach.
var foldedLetters = map[rune]string{
	'ß': "ss", 'æ': "ae", 'œ': "oe", 'ø': "o", 'ł': "l", 'đ': "d", 'ð': "d", 'þ': "th", 'ı': "i",
}

// SlugBase is the part of a slug made from a name: lower-case ASCII letters
// and digits, runs of anything else one hyphen, accents dropped ("Café
// Olé!" is "cafe-ole"), at most MaxSlugBase characters cut at a hyphen where
// one is near, beginning with a letter ("app-" before a name that begins with
// a digit) and never ending with a hyphen. A name with nothing to keep is
// "app".
func SlugBase(name string) string {
	var b strings.Builder
	hyphen := false
	for _, r := range norm.NFD.String(strings.ToLower(name)) {
		if unicode.Is(unicode.Mn, r) {
			continue // a combining accent
		}
		if s, ok := foldedLetters[r]; ok {
			b.WriteString(s)
			hyphen = false
			continue
		}
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			b.WriteRune(r)
			hyphen = false
			continue
		}
		if !hyphen && b.Len() > 0 {
			b.WriteByte('-')
			hyphen = true
		}
	}
	s := strings.Trim(b.String(), "-")
	if s == "" {
		return "app"
	}
	if s[0] >= '0' && s[0] <= '9' {
		s = "app-" + s
	}
	if len(s) > MaxSlugBase {
		s = s[:MaxSlugBase]
		// Cut at the last hyphen where that keeps most of it, so a word is
		// not split.
		if i := strings.LastIndexByte(s, '-'); i >= MaxSlugBase*2/3 {
			s = s[:i]
		}
		s = strings.TrimRight(s, "-")
	}
	return s
}

// NewSlug is a slug made from name as a project's is: SlugBase(name), a
// hyphen and SlugSuffixLen random letters and digits. It is free of other
// projects' slugs but by chance, which the store's unique index catches.
func NewSlug(name string) string { return SlugBase(name) + "-" + slugSuffix() }

// SlugHasBase says whether slug is base and a suffix: one CreateProject (or
// RenameProjectSlug) made from a name whose SlugBase is base.
func SlugHasBase(slug, base string) bool {
	rest, ok := strings.CutPrefix(slug, base+"-")
	if !ok || len(rest) != SlugSuffixLen {
		return false
	}
	for _, r := range rest {
		if !strings.ContainsRune(suffixAlphabet, r) {
			return false
		}
	}
	return true
}

const suffixAlphabet = "abcdefghijklmnopqrstuvwxyz0123456789"

// slugSuffix is SlugSuffixLen random letters and digits (a variable, for a
// test to make one collide).
var slugSuffix = randomSuffix

func randomSuffix() string {
	var raw [SlugSuffixLen]byte
	if _, err := rand.Read(raw[:]); err != nil {
		panic(err)
	}
	out := make([]byte, SlugSuffixLen)
	for i, c := range raw {
		// 256 is not a multiple of 36: a slight lean toward the first few
		// characters, which a uniqueness suffix does not mind.
		out[i] = suffixAlphabet[int(c)%len(suffixAlphabet)]
	}
	return string(out)
}
