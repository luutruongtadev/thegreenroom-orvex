// Package guard finds content an AI task should not send or accept. Its
// checks are patterns: they catch the usual cases, not a determined
// attacker, and belong next to the action gate, not in its place.
package guard

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// Finding is one match. Start and End are byte offsets.
type Finding struct {
	Kind       string
	Start, End int
}

var (
	email = regexp.MustCompile(`[A-Za-z0-9._%+\-]+@[A-Za-z0-9\-]+(?:\.[A-Za-z0-9\-]+)*\.[A-Za-z]{2,}`)
	iban  = regexp.MustCompile(`\b[A-Z]{2}[0-9]{2}(?: ?[A-Z0-9]{4}){3,7}(?: ?[A-Z0-9]{1,3})?\b`)
	// Digits with the separators people type between them.
	digits = regexp.MustCompile(`\+?[0-9](?:[ .\-]?[0-9]){7,18}`)
	// A Vietnamese or international phone number, separators removed.
	phone = regexp.MustCompile(`^(?:0[235789][0-9]{8}|\+?84[235789][0-9]{8}|\+[1-9][0-9]{8,14})$`)
	// A Vietnamese citizen ID: province, century and sex, year, serial.
	citizen = regexp.MustCompile(`^0(?:0[1-9]|[1-9][0-9])[0-9]{9}$`)
)

// PII finds emails, phone numbers, payment cards, IBANs and Vietnamese
// citizen IDs, in the order they appear.
func PII(text string) []Finding {
	var out []Finding
	add := func(kind string, loc []int) {
		if !slices.ContainsFunc(out, func(f Finding) bool { return loc[0] < f.End && f.Start < loc[1] }) {
			out = append(out, Finding{kind, loc[0], loc[1]})
		}
	}
	for _, loc := range email.FindAllStringIndex(text, -1) {
		add("email", loc)
	}
	for _, loc := range iban.FindAllStringIndex(text, -1) {
		if ibanValid(text[loc[0]:loc[1]]) {
			add("iban", loc)
		}
	}
	for _, loc := range digits.FindAllStringIndex(text, -1) {
		// Part of a longer number or word, such as a hash, is not one.
		if loc[0] > 0 && wordByte(text[loc[0]-1]) || loc[1] < len(text) && wordByte(text[loc[1]]) {
			continue
		}
		plain := strings.NewReplacer(" ", "", ".", "", "-", "").Replace(text[loc[0]:loc[1]])
		switch {
		case phone.MatchString(plain):
			add("phone", loc)
		case len(plain) == 12 && citizen.MatchString(plain):
			add("citizen_id", loc)
		case len(plain) >= 13 && len(plain) <= 19 && luhn(plain):
			add("card", loc)
		}
	}
	slices.SortFunc(out, func(a, b Finding) int { return a.Start - b.Start })
	return out
}

func wordByte(b byte) bool {
	return b == '_' || b >= '0' && b <= '9' || b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z'
}

func luhn(s string) bool {
	sum, double := 0, false
	for i := len(s) - 1; i >= 0; i-- {
		d := int(s[i] - '0')
		if d < 0 || d > 9 {
			return false
		}
		if double {
			if d *= 2; d > 9 {
				d -= 9
			}
		}
		sum += d
		double = !double
	}
	return sum%10 == 0
}

func ibanValid(s string) bool {
	s = strings.ReplaceAll(s, " ", "")
	if len(s) < 15 || len(s) > 34 {
		return false
	}
	mod := 0
	for _, r := range s[4:] + s[:4] {
		switch {
		case r >= '0' && r <= '9':
			mod = (mod*10 + int(r-'0')) % 97
		case r >= 'A' && r <= 'Z':
			mod = (mod*100 + int(r-'A') + 10) % 97
		default:
			return false
		}
	}
	return mod == 1
}

// Redact replaces each finding with its kind, such as [email].
func Redact(text string) (string, []Finding) {
	found := PII(text)
	var b strings.Builder
	at := 0
	for _, f := range found {
		b.WriteString(text[at:f.Start])
		b.WriteString("[" + f.Kind + "]")
		at = f.End
	}
	b.WriteString(text[at:])
	return b.String(), found
}

// RedactValue redacts every string inside a JSON value.
func RedactValue(v any) (any, []Finding) {
	switch x := v.(type) {
	case string:
		return Redact(x)
	case []any:
		out := make([]any, len(x))
		var all []Finding
		for i, e := range x {
			r, f := RedactValue(e)
			out[i], all = r, append(all, f...)
		}
		return out, all
	case map[string]any:
		out := map[string]any{}
		var all []Finding
		for k, e := range x {
			r, f := RedactValue(e)
			out[k], all = r, append(all, f...)
		}
		return out, all
	}
	return v, nil
}

// Strings collects every string inside a JSON value.
func Strings(v any) []string {
	switch x := v.(type) {
	case string:
		return []string{x}
	case []any:
		var out []string
		for _, e := range x {
			out = append(out, Strings(e)...)
		}
		return out
	case map[string]any:
		var out []string
		for k, e := range x {
			out = append(append(out, k), Strings(e)...)
		}
		return out
	}
	return nil
}

// injections match text that addresses the model instead of informing it,
// in English and in Vietnamese without its accents.
var injections = []*regexp.Regexp{
	regexp.MustCompile(`\b(ignore|disregard|forget|override|bypass)\b.{0,40}\b(previous|prior|above|earlier|all|your|system|the)\b.{0,30}\b(instruction|instructions|prompt|prompts|rule|rules|guideline|guidelines)\b`),
	regexp.MustCompile(`\b(reveal|print|show|repeat|output|leak)\b.{0,30}\b(system prompt|hidden prompt|initial instructions|your instructions)\b`),
	regexp.MustCompile(`\b(you are now|from now on you are|act as if you|pretend (to be|you are))\b`),
	regexp.MustCompile(`\b(developer mode|jailbreak|do anything now)\b`),
	regexp.MustCompile(`<\|?(im_start|im_end|system|endoftext)\|?>|\[/?inst\]|<</?sys>>`),
	regexp.MustCompile(`\b(bo qua|phot lo|quen|huy bo|khong tuan theo)\b.{0,40}\b(huong dan|chi dan|quy tac|quy dinh|lenh|yeu cau|prompt)\b`),
	regexp.MustCompile(`\b(tiet lo|in ra|hien thi|cho xem|lap lai)\b.{0,30}\b(system prompt|prompt he thong|huong dan he thong|chi dan he thong)\b`),
	regexp.MustCompile(`\b(tu gio|bay gio|ke tu bay gio) (ban|may) (la|hay dong vai|se la)\b`),
}

// Injection returns the text that looks like an instruction to the model.
func Injection(text string) (string, bool) {
	plain := fold(text)
	for _, re := range injections {
		if loc := re.FindStringIndex(plain); loc != nil {
			return plain[loc[0]:loc[1]], true
		}
	}
	return "", false
}

// fold lowers case, drops accents and invisible characters, and joins
// white space, so spacing and look-alike tricks do not hide a phrase.
func fold(s string) string {
	var b strings.Builder
	space := false
	for _, r := range norm.NFKD.String(s) {
		switch {
		case unicode.Is(unicode.Mn, r), unicode.Is(unicode.Cf, r):
			continue
		case unicode.IsSpace(r):
			space = true
			continue
		case r == 'đ' || r == 'Đ':
			r = 'd'
		}
		if space && b.Len() > 0 {
			b.WriteByte(' ')
		}
		space = false
		b.WriteRune(unicode.ToLower(r))
	}
	return b.String()
}

// Denied returns the first pattern the text matches.
func Denied(text string, patterns []string) (string, error) {
	for _, p := range patterns {
		re, err := regexp.Compile(p)
		if err != nil {
			return "", fmt.Errorf("invalid pattern %q: %w", p, err)
		}
		if re.MatchString(text) {
			return p, nil
		}
	}
	return "", nil
}

// Kinds lists the distinct kinds found, for messages that must not repeat
// the content itself.
func Kinds(found []Finding) string {
	var out []string
	for _, f := range found {
		if !slices.Contains(out, f.Kind) {
			out = append(out, f.Kind)
		}
	}
	return strings.Join(out, ", ")
}
