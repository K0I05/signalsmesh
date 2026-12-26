package camsim

import (
	"crypto/sha1"
	"fmt"
)

// uuidFor makes an identity that stays the same from one start to the next.
func uuidFor(name string, port int) string {
	b := sha1.Sum([]byte(fmt.Sprintf("signalsmesh camsim %s %d", name, port)))
	b[6], b[8] = b[6]&0x0f|0x50, b[8]&0x3f|0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}
