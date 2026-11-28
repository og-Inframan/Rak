package kit

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode"
)

// Staff is one entry of ADMIN_STAFF: an email or a phone, and whether they
// are an owner.
type Staff struct {
	Email string // lower case; "" for a phone
	Phone string // "+91" and its 10 digits; "" for an email
	Owner bool
}

// String is the entry as ADMIN_STAFF writes it.
func (s Staff) String() string {
	who := s.Email
	if who == "" {
		who = s.Phone
	}
	if s.Owner {
		who += " (owner)"
	}
	return who
}

// Who is the entry's email or phone: what the engine matches a person by.
func (s Staff) Who() string {
	if s.Email != "" {
		return s.Email
	}
	return s.Phone
}

const ownerMark = "(owner)"

var emailRe = regexp.MustCompile(`^[a-z0-9.!#$%&'*+/=?^_{|}~-]+@[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)+$`)

// ParseStaff reads ADMIN_STAFF as every RAK app does: entries separated by
// commas (or one a line), each a Google email address or an Indian mobile
// number, with " (owner)" after it for an owner. It refuses a setting that
// names no one, an empty entry, an entry that is neither, and someone named
// twice, saying which.
func ParseStaff(setting string) ([]Staff, error) {
	setting = strings.TrimSpace(setting)
	if setting == "" {
		return nil, errors.New("ADMIN_STAFF names no one: list each person's Google email or Indian mobile number, separated by commas")
	}
	var list []Staff
	seen := map[string]string{}
	for _, line := range strings.Split(setting, "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		for _, raw := range strings.Split(line, ",") {
			entry := strings.TrimSpace(raw)
			if entry == "" {
				return nil, fmt.Errorf("ADMIN_STAFF has an empty entry in %q: separate the people with one comma each", strings.TrimSpace(line))
			}
			s, err := parseEntry(entry)
			if err != nil {
				return nil, err
			}
			key := s.Email + s.Phone
			if first, ok := seen[key]; ok {
				return nil, fmt.Errorf("ADMIN_STAFF names %s twice (%q and %q): list each person once", key, first, entry)
			}
			seen[key] = entry
			list = append(list, s)
		}
	}
	return list, nil
}

// StaffWho is each entry's email or phone, as the engine's Options.Staff
// takes them.
func StaffWho(list []Staff) []string {
	out := make([]string, 0, len(list))
	for _, s := range list {
		out = append(out, s.Who())
	}
	return out
}

func parseEntry(entry string) (Staff, error) {
	var s Staff
	who := entry
	if rest, ok := strings.CutSuffix(entry, ownerMark); ok {
		s.Owner = true
		who = strings.TrimSpace(rest)
	}
	if strings.ContainsAny(who, "()<>") {
		return Staff{}, fmt.Errorf(`ADMIN_STAFF: %q is not an entry: write an email address or a mobile number alone, with " (owner)" after it for an owner, and no name`, entry)
	}
	if strings.Contains(who, "@") {
		email := strings.ToLower(who)
		if !emailRe.MatchString(email) {
			return Staff{}, fmt.Errorf("ADMIN_STAFF: %q is not an email address", entry)
		}
		s.Email = email
		return s, nil
	}
	digits, ok := normalizePhone(who)
	if !ok {
		return Staff{}, fmt.Errorf("ADMIN_STAFF: %q is neither an email address nor an Indian mobile number (10 digits starting 6 to 9, with or without +91 or a 0 before them, such as +91 98765 43210)", entry)
	}
	s.Phone = "+91" + digits
	return s, nil
}

// NormalizePhone is an Indian mobile number as RAK Kit keeps one,
// +91XXXXXXXXXX; ok false for anything but 10 digits starting 6 to 9 (with
// spaces anywhere, and +91, 91 or 0 before them).
func NormalizePhone(raw string) (string, bool) {
	d, ok := normalizePhone(raw)
	if !ok {
		return "", false
	}
	return "+91" + d, true
}

// normalizePhone is an Indian mobile number's 10 digits, as RAK Kit reads one:
// spaces taken off, then a leading +91, or a 91 before 10 digits, or a 0
// before 10 digits; ok false for anything but 10 digits starting 6 to 9.
func normalizePhone(raw string) (digits string, ok bool) {
	s := strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return -1
		}
		return r
	}, raw)
	switch {
	case strings.HasPrefix(s, "+91"):
		s = s[3:]
	case len(s) == 12 && strings.HasPrefix(s, "91"):
		s = s[2:]
	case len(s) == 11 && strings.HasPrefix(s, "0"):
		s = s[1:]
	}
	if len(s) != 10 || s[0] < '6' || s[0] > '9' {
		return "", false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return "", false
		}
	}
	return s, true
}
