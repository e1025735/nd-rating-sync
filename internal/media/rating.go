package media

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/e1025735/nd-rating-sync/internal/logging"
)

const (
	wmp1Star       = 1
	wmp2Star       = 64
	wmp3Star       = 128
	wmp4Star       = 196
	iTunes1StarMax = 20
	iTunes2StarMax = 40
	iTunes3StarMax = 60
	iTunes4StarMax = 80
	musicBee1Star  = 20
	musicBee2Star  = 40
	musicBee3Star  = 60
	musicBee4Star  = 80
	musicBee5Star  = 100

	// fmpsWholeStarTolerance absorbs float noise in values like "0.6" or
	// "0.60000002" while still rejecting half stars (0.1 steps = 0.5 star).
	fmpsWholeStarTolerance = 0.05
)

/*
popmWholeStarValues maps the exact POPM bytes MusicBee and MediaMonkey write
for whole stars. Both players share one table, and it is NOT monotonic with
the half stars they also write (½★=13, 1½★=54, 2½★=118, 3½★=186, 4½★=242):
½★ is a larger byte than 1★. Range-based decoding therefore cannot work for
these players; only exact values are accepted, and half stars (Navidrome has
none) or anything else is reported as unrated.
*/
var popmWholeStarValues = map[byte]int{1: 1, 64: 2, 128: 3, 196: 4, 255: 5}

// popmMediaMonkeyLegacyValues are whole-star bytes written by MediaMonkey 3.x
// (1★=23, 5★=252) before it switched to the shared table above.
var popmMediaMonkeyLegacyValues = map[byte]int{23: 1, 252: 5}

var popmHalfStarValues = map[byte]int{
	13:  1, // 0.5
	54:  3, // 1.5
	118: 5, // 2.5
	186: 7, // 3.5
	242: 9, // 4.5
}

// popmMusicBeeToStars decodes a POPM byte written by MusicBee ("MusicBee").
func popmMusicBeeToStars(b byte) int {
	return popmWholeStarValues[b]
}

// popmMediaMonkeyToStars decodes a POPM byte written by MediaMonkey
// ("no@email"), including its legacy 3.x whole-star values.
func popmMediaMonkeyToStars(b byte) int {
	if stars, ok := popmWholeStarValues[b]; ok {
		return stars
	}
	return popmMediaMonkeyLegacyValues[b]
}

func popmHalfStars(b byte) (int, bool) {
	units, ok := popmHalfStarValues[b]
	return units, ok
}

/*
fmpsToStars reads the FMPS_Rating float (0.0–1.0) and turns it into a 1–5 star value.
Only whole stars (0.2, 0.4 … 1.0) are accepted here. r.fmps detects and
handles half-star values first. An empty value or 0 is unrated too.

A value that is not a number (the whole trimmed string must parse) or lies
outside 0.0–1.0 — e.g. a tool that wrote stars ("4") or percent ("80") into
the field — is an error: the caller reports the file as unreadable, so
nothing is written and nothing is cleared.
*/
func fmpsToStars(s string) (int, bool, error) {
	logging.Trace(fmt.Sprintf("nd-rating-sync: fmpsToStars start s=%q", s))
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, false, nil
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return 0, false, fmt.Errorf("FMPS_Rating %q is not a number", s)
	}
	// NaN fails every comparison, so it is rejected explicitly.
	if math.IsNaN(f) || f < 0 || f > 1 {
		return 0, false, fmt.Errorf("FMPS_Rating %q is outside 0.0–1.0", s)
	}
	if f == 0 {
		return 0, false, nil
	}

	scaled := f * 5
	stars := int(math.Round(scaled))
	if stars < 1 || math.Abs(scaled-float64(stars)) > fmpsWholeStarTolerance {
		logging.Trace(fmt.Sprintf("nd-rating-sync: fmpsToStars stop, not a whole star s=%q", s))
		return 0, false, nil
	}
	logging.Trace(fmt.Sprintf("nd-rating-sync: fmpsToStars done s=%q", s))
	return stars, true, nil
}

// fmpsHalfStars recognises exact half-star FMPS values (0.1, 0.3, 0.5,
// 0.7 and 0.9) and returns the rating in half-star units.
func fmpsHalfStars(s string) (int, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, false
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(f) || f < 0 || f > 1 || f == 0 {
		return 0, false
	}
	scaledHalves := f * 10
	nearest := math.Round(scaledHalves)
	if math.Abs(scaledHalves-nearest) > fmpsWholeStarTolerance {
		return 0, false
	}
	if int(nearest)%2 == 0 {
		return 0, false
	}
	return int(nearest), true
}

// ErrNotWholeStar reports a file whose rating tag holds a value Navidrome
// cannot show: an out-of-range value, or a half star when the configured
// action is skip. The file is rated, so it is neither written nor cleared.
var ErrNotWholeStar = errors.New("the rating tag holds a half star or an out-of-range value, which Navidrome cannot show")

// ratings collects the rating every source holds in one file; pick then
// chooses by tagOrder. Each format's parser fills it while it walks the tags.
//
// A source whose value is empty or 0 holds no rating (the file is rated 0
// stars by it) and records nothing.
type ratings struct {
	path     string           // for trace lines only
	found    map[string]int   // source → stars
	invalid  map[string]error // source → error of a value that is present but invalid
	unusable map[string]bool  // source → holds a half star or an out-of-range value
	half     map[string]int   // source → rating in half-star units (1 = 0.5 star)
}

func newRatings(path string) *ratings {
	return &ratings{path: path, found: map[string]int{}, invalid: map[string]error{}, unusable: map[string]bool{}, half: map[string]int{}}
}

// decoded records the result of a converter that reports 0 for anything
// that is not a whole-star rating. zero tells whether the raw value itself
// was empty or 0: then the source holds no rating; otherwise a 0 result
// means the value is a half star or out of range, and the source is marked
// unusable.
func (r *ratings) decoded(stars int, zero bool, sources ...string) {
	if stars > 0 {
		r.set(stars, sources...)
		return
	}
	if zero {
		return
	}
	for _, s := range sources {
		r.unusable[s] = true
	}
	logging.Trace(fmt.Sprintf("nd-rating-sync: %s holds a rating that is not a whole star in %q", strings.Join(sources, " and "), r.path))
}

// isZeroValue reports whether a text rating value is empty or the number 0,
// i.e. holds no rating.
func isZeroValue(s string) bool {
	s = strings.TrimSpace(s)
	if s == "" {
		return true
	}
	f, err := strconv.ParseFloat(s, 64)
	return err == nil && f == 0
}

// set records stars for each of sources. 0 (unrated) records nothing.
func (r *ratings) set(stars int, sources ...string) {
	if stars <= 0 {
		return
	}
	for _, s := range sources {
		r.found[s] = stars
	}
	logging.Trace(fmt.Sprintf("nd-rating-sync: found %d stars for %s in %q", stars, strings.Join(sources, " and "), r.path))
}

// parsed records the result of a converter that rejects invalid values: an
// error marks sources invalid, otherwise the stars are set when ok.
func (r *ratings) parsed(stars int, ok bool, err error, sources ...string) {
	if err != nil {
		for _, s := range sources {
			r.invalid[s] = err
		}
		return
	}
	if ok {
		r.set(stars, sources...)
	}
}

// fmps records an FMPS_Rating value. FMPS reads it, and so does MediaMonkey
// as the fallback behind its own field.
func (r *ratings) fmps(value string) {
	if units, ok := fmpsHalfStars(value); ok {
		r.half["FMPS"] = units
		r.half["MediaMonkey"] = units
		logging.Trace(fmt.Sprintf("nd-rating-sync: FMPS_Rating holds a half star in %q", r.path))
		return
	}
	stars, _, err := fmpsToStars(value)
	if err != nil {
		r.parsed(0, false, err, "FMPS", "MediaMonkey")
		return
	}
	r.decoded(stars, isZeroValue(value), "FMPS", "MediaMonkey")
}

// own records the value of a source's own field, which outranks a fallback
// field already recorded for it (MediaMonkey's POPM, RATE or RATING over an
// FMPS_Rating): a whole star, a half star or an out-of-range value replaces
// whatever the fallback recorded, so a half star in the own field is never
// overridden by the fallback's rating. An empty or 0 value leaves the
// fallback in place.
func (r *ratings) own(stars int, zero bool, source string) {
	if stars <= 0 && zero {
		return
	}
	delete(r.found, source)
	delete(r.invalid, source)
	delete(r.half, source)
	r.decoded(stars, zero, source)
}

func (r *ratings) ownHalf(units int, source string) {
	delete(r.found, source)
	delete(r.invalid, source)
	delete(r.unusable, source)
	r.half[source] = units
	logging.Trace(fmt.Sprintf("nd-rating-sync: %s holds a half star in %q", source, r.path))
}

// has reports whether a rating was recorded for source.
func (r *ratings) has(source string) bool {
	_, ok := r.found[source]
	return ok
}

// pick returns the rating of the first source in tagOrder (see pickRating).
func (r *ratings) pick(tagOrder []string, halfRatingAction ...string) (int, bool, error) {
	action := "skip"
	if len(halfRatingAction) > 0 {
		action = halfRatingAction[0]
	}
	return pickRatingWithAction(tagOrder, r.found, r.invalid, r.unusable, r.half, action)
}

// pickRating returns the rating of the first source in tagOrder that the
// file holds. found maps a source to its stars; invalid maps a source to the
// error of a value that is present but invalid. Reaching an invalid source
// before any valid one is an error, so the file is unreadable rather than
// taking a rating from a later source or counting as untagged.
//
// unusable marks sources that hold a half star or an out-of-range value. A
// later source with a whole-star rating still wins; when none has one, the
// result is ErrNotWholeStar, so the file is rated but not untagged and its
// Navidrome rating is never cleared because of it.
func pickRating(tagOrder []string, found map[string]int, invalid map[string]error, unusable map[string]bool) (int, bool, error) {
	return pickRatingWithAction(tagOrder, found, invalid, unusable, nil, "skip")
}

func pickRatingWithAction(tagOrder []string, found map[string]int, invalid map[string]error, unusable map[string]bool, half map[string]int, action string) (int, bool, error) {
	sawUnusable := false
	sawHalfUnits := 0
	for _, format := range tagOrder {
		if stars, ok := found[format]; ok {
			return stars, true, nil
		}
		if err := invalid[format]; err != nil {
			return 0, false, err
		}
		if half != nil {
			if units, ok := half[format]; ok {
				if sawHalfUnits == 0 {
					sawHalfUnits = units
				}
				switch action {
				case "round_up", "round_down":
					// A later whole-star source still wins, matching existing
					// priority behavior for unusable/half-star values.
				default:
					sawUnusable = true
				}
			}
		}
		if unusable[format] {
			sawUnusable = true
		}
	}
	if sawHalfUnits > 0 {
		switch action {
		case "round_up":
			return (sawHalfUnits + 1) / 2, true, nil
		case "round_down":
			return sawHalfUnits / 2, true, nil
		}
	}
	if sawUnusable {
		return 0, false, ErrNotWholeStar
	}
	return 0, false, nil
}

/*
popmWMPToStars decodes a POPM byte written by Windows Media Player.
WMP's internal scale runs 0–255 with fixed star breakpoints (1, 64, 128, 196, 255),
so the byte ranges between those points all collapse to the lower star.
Byte 0 means unrated; anything above 197 is treated as 5 stars.
*/
func popmWMPToStars(b byte) int {
	switch {
	case b == 0:
		return 0 // unrated
	case b <= wmp1Star:
		return 1
	case b <= wmp2Star:
		return 2
	case b <= wmp3Star:
		return 3
	case b <= wmp4Star:
		return 4
	default:
		return 5
	}
}

/*
sharedUserRatingToStars decodes the WMA WM/SharedUserRating value. Windows
uses a 0–99 scale (WMP writes 1/25/50/75/99) and groups the values into
stars with the same ranges as the Windows System.Rating property.
0 means unrated; values above 99 are out of range and reported as unrated.
*/
func sharedUserRatingToStars(v uint32) int {
	switch {
	case v == 0 || v > 99:
		return 0
	case v <= 12:
		return 1
	case v <= 37:
		return 2
	case v <= 62:
		return 3
	case v <= 87:
		return 4
	default:
		return 5
	}
}

/*
ratingIntToStars parses a plain integer star count in the range 1–5.
Used by foobar2000-style tags (TXXX:RATING in MP3, RATING Vorbis comment
in FLAC / Ogg / Opus) where the value is just the star count as a string.
Empty, "0", or out-of-range values are reported as unrated.
*/
func ratingIntToStars(s string) (int, bool) {
	logging.Trace(fmt.Sprintf("nd-rating-sync: ratingIntToStars start s=%q", s))
	s = strings.TrimSpace(s)
	if s == "" {
		logging.Trace(fmt.Sprintf("nd-rating-sync: ratingIntToStars stop, zero s=%q", s))
		return 0, false
	}

	n, err := strconv.Atoi(s)
	if err != nil {
		logging.Trace(fmt.Sprintf("nd-rating-sync: ratingIntToStars stop, error s=%q", s))
		return 0, false
	}

	if n < 1 || n > 5 {
		logging.Trace(fmt.Sprintf("nd-rating-sync: ratingIntToStars stop, out of bounds s=%q", s))
		return 0, false
	}

	logging.Trace(fmt.Sprintf("nd-rating-sync: ratingIntToStars done s=%q", s))
	return n, true
}

/*
ratingMusicBeeToStars parses a 0–100 rating in steps of 20 into 1–5 stars.
MusicBee and MediaMonkey both write this scale: RATING Vorbis comment in
FLAC / Ogg / Opus, and the RATE / rate freeform atom in M4A.
Empty, half-star (10, 30 … 90) or out-of-range values are reported as unrated.
*/
func ratingMusicBeeToStars(s string) (int, bool) {
	logging.Trace(fmt.Sprintf("nd-rating-sync: ratingMusicBeeToStars start s=%q", s))
	s = strings.TrimSpace(s)
	if s == "" {
		logging.Trace(fmt.Sprintf("nd-rating-sync: ratingMusicBeeToStars stop, zero s=%q", s))
		return 0, false
	}

	n, err := strconv.Atoi(s)
	if err != nil {
		logging.Trace(fmt.Sprintf("nd-rating-sync: ratingMusicBeeToStars stop, error s=%q", s))
		return 0, false
	}

	if n < 0 || n > musicBee5Star {
		logging.Trace(fmt.Sprintf("nd-rating-sync: ratingMusicBeeToStars stop, out of bounds s=%q", s))
		return 0, false
	}

	logging.Trace(fmt.Sprintf("nd-rating-sync: ratingMusicBeeToStars done s=%q", s))
	// Compared as a number, so "060" or "+60" read like "60".
	switch n {
	case musicBee1Star:
		return 1, true
	case musicBee2Star:
		return 2, true
	case musicBee3Star:
		return 3, true
	case musicBee4Star:
		return 4, true
	case musicBee5Star:
		return 5, true
	default:
		return 0, false
	}
}

// ratingMusicBeeHalfStars recognises MusicBee/MediaMonkey's half-star values
// 10, 30, 50, 70 and 90 on their 0–100 scale.
func ratingMusicBeeHalfStars(s string) (int, bool) {
	n, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil || n < 0 || n > 100 {
		return 0, false
	}
	switch n {
	case 10:
		return 1, true
	case 30:
		return 3, true
	case 50:
		return 5, true
	case 70:
		return 7, true
	case 90:
		return 9, true
	default:
		return 0, false
	}
}

// ratingIntHalfStars recognises a decimal half-star on foobar2000-style
// plain-star fields, for example "3.5".
func ratingIntHalfStars(s string) (int, bool) {
	f, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil || math.IsNaN(f) || f < 0.5 || f > 4.5 {
		return 0, false
	}
	halfUnits := math.Round(f * 2)
	if math.Abs(f*2-halfUnits) > 0.001 || int(halfUnits)%2 == 0 {
		return 0, false
	}
	return int(halfUnits), true
}

/*
ratingPercentToStars reads the 0–100 value of the iTunes-style MP4 "rating"
atom with the same ranges as popmITunesToStars (1–20 → 1 star … 81–100 → 5
stars); empty or 0 is unrated. A value that is not a whole number or lies
outside 0–100 is an error, so a broken value never becomes a rating.
*/
func ratingPercentToStars(s string) (int, bool, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, false, nil
	}
	n, err := strconv.Atoi(s)
	if err != nil {
		return 0, false, fmt.Errorf("rating %q is not a whole number", s)
	}
	if n < 0 || n > 100 {
		return 0, false, fmt.Errorf("rating %q is outside 0–100", s)
	}
	if n == 0 {
		return 0, false, nil
	}
	return popmITunesToStars(byte(n)), true, nil
}

/*
popmITunesToStars decodes a POPM byte written by iTunes / Apple Music.
iTunes spreads its 5 stars evenly across 0–100 in steps of 20, so the
mapping is straightforward. Values between steps round up to the next star.
*/
func popmITunesToStars(b byte) int {
	switch {
	case b == 0:
		return 0 // unrated
	case b <= iTunes1StarMax:
		return 1
	case b <= iTunes2StarMax:
		return 2
	case b <= iTunes3StarMax:
		return 3
	case b <= iTunes4StarMax:
		return 4
	default:
		return 5
	}
}
