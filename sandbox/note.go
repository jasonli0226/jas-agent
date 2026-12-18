package sandbox

import "strings"

// wallMarkers are the errors a command gets when the sandbox refuses it.
// Ordinary permission problems inside the project print the same text, so
// the note is informational and must never carry core.PolicyRetryHint: the
// model may fix such a file and retry.
var wallMarkers = []string{"Permission denied", "Operation not permitted", "Read-only file system"}

// wallNote is the note a failed sandboxed command's result ends with when
// its output shows a wall marker, "" otherwise.
func wallNote(output string, writable []string) string {
	for _, m := range wallMarkers {
		if strings.Contains(output, m) {
			return "sandbox: commands run in a sandbox that allows writes only under " +
				strings.Join(writable, ", ") +
				" and blocks reads of ~/.ssh, ~/.aws, the jas home and other deny-listed folders; the error may come from it, or from an ordinary permission problem"
		}
	}
	return ""
}
