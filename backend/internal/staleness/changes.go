package staleness

import "strings"

// Change is one commit classified by its Conventional Commits subject. Type is "" when
// the subject isn't conventional; BreakingBody carries a `BREAKING CHANGE:` footer.
type Change struct {
	Hash         string
	Type         string
	Subject      string
	Breaking     bool
	BreakingBody string
}

// Changes lists the git range from..to at dir, newest first. bitwing has no release
// tags, so build commit and target commit bound the range; an empty range is not an error.
func Changes(dir, from, to string) ([]Change, error) {
	// safety: US (\x1f) between fields and RS (\x1e) between commits so a subject
	// or body carrying newlines can't be confused for a field or record boundary.
	const fmtStr = "--format=%H%x1f%s%x1f%b%x1e"
	rng := from + ".." + to
	out, err := gitOut(dir, "log", fmtStr, rng)
	if err != nil {
		return nil, err
	}
	var changes []Change
	for _, rec := range strings.Split(out, "\x1e") {
		rec = strings.Trim(rec, "\n")
		if rec == "" {
			continue
		}
		fields := strings.SplitN(rec, "\x1f", 3)
		if len(fields) < 2 {
			continue
		}
		body := ""
		if len(fields) == 3 {
			body = fields[2]
		}
		typ, breaking, note := classify(fields[1], body)
		changes = append(changes, Change{
			Hash:         fields[0],
			Type:         typ,
			Subject:      fields[1],
			Breaking:     breaking,
			BreakingBody: note,
		})
	}
	return changes, nil
}

// A `!` before the colon or a `BREAKING CHANGE:` footer marks the change breaking.
func classify(subject, body string) (typ string, breaking bool, note string) {
	if i := strings.IndexByte(subject, ':'); i > 0 {
		prefix := subject[:i]
		if strings.HasSuffix(prefix, "!") {
			breaking = true
			prefix = strings.TrimSuffix(prefix, "!")
		}
		if p := strings.IndexByte(prefix, '('); p >= 0 {
			prefix = prefix[:p]
		}
		typ = strings.TrimSpace(prefix)
	}
	for _, line := range strings.Split(body, "\n") {
		l := strings.TrimSpace(line)
		for _, marker := range []string{"BREAKING CHANGE:", "BREAKING-CHANGE:"} {
			if strings.HasPrefix(l, marker) {
				breaking = true
				note = strings.TrimSpace(strings.TrimPrefix(l, marker))
			}
		}
	}
	return typ, breaking, note
}

// CompareURL returns "" when there is no origin or its URL isn't a recognizable git host.
func CompareURL(dir, from, to string) string {
	remote, err := gitOut(dir, "remote", "get-url", "origin")
	if err != nil {
		return ""
	}
	base := remoteToHTTPS(remote)
	if base == "" {
		return ""
	}
	return base + "/compare/" + from + "..." + to
}

// remoteToHTTPS returns "" for any remote URL form it doesn't recognize.
func remoteToHTTPS(remote string) string {
	remote = strings.TrimSpace(remote)
	remote = strings.TrimSuffix(remote, ".git")
	switch {
	case strings.HasPrefix(remote, "https://"), strings.HasPrefix(remote, "http://"):
		return remote
	case strings.HasPrefix(remote, "ssh://"):
		rest := strings.TrimPrefix(remote, "ssh://")
		rest = strings.TrimPrefix(rest, "git@")
		host, path, ok := strings.Cut(rest, "/")
		if !ok {
			return ""
		}
		return "https://" + host + "/" + path
	case strings.HasPrefix(remote, "git@"):
		rest := strings.TrimPrefix(remote, "git@")
		host, path, ok := strings.Cut(rest, ":")
		if !ok {
			return ""
		}
		return "https://" + host + "/" + path
	}
	return ""
}
