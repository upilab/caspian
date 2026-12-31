// The order of Caspian's versions.
//
// Self-update never installs a version older than the one that runs, so it must know which of two
// versions came first.
//
// Key responsibilities:
//
//   - Form: X.Y.Z, with an optional pre-release after a dash, such as 0.3.0-rc.1 ([versionForm]).
//   - Order: as in semantic versioning (semver.org, section 11), so 0.3.0-rc.1 comes before 0.3.0
//     ([olderVersion]).

package selfupdate

import (
	"cmp"
	"regexp"
	"strconv"
	"strings"
)

// versionForm is the form of a release's version. A development build's, "dev", has another.
var versionForm = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$`)

// olderVersion reports whether version a comes before version b. A text that is no version, such
// as "dev", has no place in the order, so nothing is older than it.
func olderVersion(a, b string) bool {
	if !versionForm.MatchString(a) || !versionForm.MatchString(b) {
		return false
	}
	aNumbers, aPre, aHasPre := strings.Cut(a, "-")
	bNumbers, bPre, bHasPre := strings.Cut(b, "-")
	if c := compareParts(aNumbers, bNumbers); c != 0 {
		return c < 0
	}
	if aHasPre != bHasPre {
		return aHasPre // a pre-release comes before its release
	}
	return compareParts(aPre, bPre) < 0
}

// compareParts compares two texts by their parts between the points, from the left: numbers by
// their value, a number before a word, and words as text. When all parts of the shorter one are
// equal, it comes first.
func compareParts(a, b string) int {
	as, bs := strings.Split(a, "."), strings.Split(b, ".")
	for i := range min(len(as), len(bs)) {
		x, xErr := strconv.ParseUint(as[i], 10, 64)
		y, yErr := strconv.ParseUint(bs[i], 10, 64)
		var c int
		switch {
		case xErr == nil && yErr == nil:
			c = cmp.Compare(x, y)
		case xErr == nil:
			c = -1
		case yErr == nil:
			c = 1
		default:
			c = strings.Compare(as[i], bs[i])
		}
		if c != 0 {
			return c
		}
	}
	return cmp.Compare(len(as), len(bs))
}
