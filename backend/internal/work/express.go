package work

import (
	"errors"
	"fmt"
)

// A change within these bounds may land as a logged action without a ticket.
const (
	DefaultExpressMaxFiles = 5
	DefaultExpressMaxLines = 50
)

// ExpressBounds is the express-lane size ceiling. A non-positive bound falls
// back to the default, so a zero value is the default ceiling.
type ExpressBounds struct {
	MaxFiles int
	MaxLines int
}

// Check reports whether a change fits the express lane; lines is the sum of
// added and deleted lines. Nothing to land is also an error.
func (b ExpressBounds) Check(files, lines int) error {
	maxFiles, maxLines := b.MaxFiles, b.MaxLines
	if maxFiles <= 0 {
		maxFiles = DefaultExpressMaxFiles
	}
	if maxLines <= 0 {
		maxLines = DefaultExpressMaxLines
	}
	if files == 0 && lines == 0 {
		return errors.New("nothing staged to send through the express lane")
	}
	if files > maxFiles {
		return fmt.Errorf("change touches %d files; the express lane caps at %d -- track it as a ticket",
			files, maxFiles)
	}
	if lines > maxLines {
		return fmt.Errorf("change is %d changed lines; the express lane caps at %d -- track it as a ticket",
			lines, maxLines)
	}
	return nil
}
