package account

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/binary"
	"fmt"
)

// Approving a new device by comparing six digits.
//
// The new device N signed in, but the server says so, and the server isn't trusted
// to decide. So a manager M checks N's keys with the person's help:
//
//	N -> server: N's keys, Commit(keys, rN)
//	M -> N:      rM                         (only once M holds the commitment)
//	N -> M:      rN                         (only once N holds rM)
//	both:        SAS(account, head, N's keys, rN, rM) -> 6 digits
//	person:      types N's digits into M, then tells N that M said yes
//
// The person types N's digits into M. A server that swaps keys or the device list
// in the middle must fix its own rN or rM before learning the other side's, so its
// digits match with probability one in a million per attempt, and each attempt needs
// the person to go through an approval, so N never repeats one by itself once it has
// revealed rN.
//
// head is the hash of the last roster entry as each side sees it, so equal digits also
// mean both look at the same device list. N can't see that the digits were equal: only
// M can, and anything M sends passes through the server. That last bit has to come from
// the person. Until they confirm it, N uses no list and shares nothing.

func Commit(p Public, rN []byte) []byte {
	h := sha256.New()
	h.Write([]byte("burrow-account-v1 commit\x00"))
	h.Write(p.bytes())
	h.Write(rN)
	return h.Sum(nil)
}

func CheckCommit(commit []byte, p Public, rN []byte) bool {
	return len(rN) == NonceN && subtle.ConstantTimeCompare(commit, Commit(p, rN)) == 1
}

// SAS is the six digits both devices show.
func SAS(account, head string, p Public, rN, rM []byte) string {
	h := sha256.New()
	fmt.Fprintf(h, "burrow-account-v1 sas\x00%s\x00%s\x00", account, head)
	h.Write(p.bytes())
	h.Write(rN)
	h.Write(rM)
	return fmt.Sprintf("%06d", binary.BigEndian.Uint64(h.Sum(nil))%1_000_000)
}

func SameSAS(a, b string) bool {
	return len(a) == 6 && subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}
