package compose

import "strconv"

// DefaultLogTail bounds the first read even when following a long-running production service.
const DefaultLogTail = "100"

// ValidLogTail gives local and deployed logs the same explicit way to request the entire history.
func ValidLogTail(value string) bool {
	if value == "all" {
		return true
	}
	_, err := strconv.ParseUint(value, 10, 64)
	return err == nil
}
