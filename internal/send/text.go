package send

import (
	"fmt"
	"strings"
	"time"
)

// Size is a number of bytes for people.
func Size(n int64) string {
	switch {
	case n < 1<<10:
		return fmt.Sprintf("%d B", n)
	case n < 1<<20:
		return fmt.Sprintf("%.0f KB", float64(n)/(1<<10))
	case n < 1<<30:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n < 1<<40:
		return fmt.Sprintf("%.2f GB", float64(n)/(1<<30))
	}
	return fmt.Sprintf("%.2f TB", float64(n)/(1<<40))
}

func count(n int, one string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %ss", n, one)
}

func left(d time.Duration) string {
	switch {
	case d < time.Minute:
		return "less than a minute left"
	case d < 2*time.Hour:
		return "about " + count(int(d.Round(time.Minute).Minutes()), "minute") + " left"
	case d < 48*time.Hour:
		return "about " + count(int(d.Round(time.Hour).Hours()), "hour") + " left"
	}
	return "about " + count(int(d.Hours()/24+.5), "day") + " left"
}

// Title says in a few words what is going on.
func (p Progress) Title() string {
	switch p.Phase {
	case Connecting:
		return "Connecting"
	case Looking:
		if p.Paused != "" {
			return "Paused"
		}
		return "Looking at the files"
	case Sending:
		if p.Paused != "" {
			return "Paused"
		}
		if p.To == "" {
			return "Sending"
		}
		return "Sending to \u201c" + p.To + "\u201d" // the folder, as its owner named it
	case Done:
		if p.Files == 0 && p.FailedCount == 0 {
			return "There were no files in there"
		}
		if p.FailedCount > 0 {
			return fmt.Sprintf("Sent, except %s", count(p.FailedCount, "file"))
		}
		return "Everything is sent"
	}
	return "Stopped"
}

// Detail is the line below the title.
func (p Progress) Detail() string {
	if p.Phase == Stopped && p.Err != nil {
		if p.Err == ErrStopped {
			return "Send the same files again to go on where it stopped."
		}
		return p.Err.Error()
	}
	if p.Paused == "there" {
		return "The other side paused this. It goes on when they let it."
	}
	if p.Waiting != "" {
		return p.Waiting + " Trying again. Nothing that was sent is lost."
	}
	switch p.Phase {
	case Looking:
		return fmt.Sprintf("%s, %s", count(p.Files, "file"), Size(p.Bytes))
	case Done:
		return fmt.Sprintf("%s, %s, all of it checked on arrival", count(p.FilesDone, "file"), Size(p.BytesDone))
	case Sending:
		parts := []string{fmt.Sprintf("%s of %s", Size(p.BytesDone), Size(p.Bytes))}
		if p.Speed > 0 {
			parts = append(parts, Size(int64(p.Speed))+"/s")
		}
		if p.Left > 0 {
			parts = append(parts, left(p.Left))
		}
		return strings.Join(parts, ", ")
	}
	return ""
}

// Count is how many files are there, while sending.
func (p Progress) Count() string {
	if p.Phase != Sending {
		return ""
	}
	t := fmt.Sprintf("%d of %s", p.FilesDone, count(p.Files, "file"))
	if p.Before > 0 {
		t += fmt.Sprintf(". %s was already there", Size(p.Before))
	}
	return t
}

// Way says how the files get there, while sending.
func (p Progress) Way() string {
	if p.Phase != Sending {
		return ""
	}
	switch p.Link {
	case Home:
		return "directly, on the same network"
	case Direct:
		return "directly, from computer to computer"
	case Relay:
		return "through the server"
	}
	return ""
}
