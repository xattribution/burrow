package edge

import (
	"io"
	"net/http"
	"time"
)

// Linger is for a handler that answered before the request had been read to its end. The
// server would hang up now, and that can take the answer with it: whoever is still sending
// sees a broken line in place of the reason. So the answer goes out, and what comes in is
// thrown away for a moment.
func Linger(w http.ResponseWriter, body io.Reader) {
	if body == nil || body == http.NoBody {
		return
	}
	rc := http.NewResponseController(w)
	if rc.SetReadDeadline(time.Now().Add(5*time.Second)) != nil || rc.Flush() != nil {
		return
	}
	if _, err := io.CopyN(io.Discard, body, 16<<20); err == io.EOF {
		_ = rc.SetReadDeadline(time.Time{}) // the connection can be used again
	}
}
