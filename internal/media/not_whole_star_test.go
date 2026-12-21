//go:build !tinygo

package media

import (
	"math/big"
	"testing"

	"github.com/bogem/id3v2/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A file read to a clean end without a rating is rated 0 stars and may be
// cleared. A file whose rating is a half star or out of range is rated: it
// must report ErrNotWholeStar, never "no rating", or clear_rating_if_untagged
// would set a 3½-star song to 0.
func TestNotWholeStar_EveryFormat(t *testing.T) {
	cases := []struct {
		name  string
		parse func() (int, bool, error)
	}{
		{"MusicBee POPM half star", func() (int, bool, error) {
			return ratingFromID3v2(makeTagWithPOPM(t, "MusicBee", 186), "", []string{"MusicBee"})
		}},
		{"MediaMonkey POPM unknown byte", func() (int, bool, error) {
			return ratingFromID3v2(makeTagWithPOPM(t, "no@email", 100), "", []string{"MediaMonkey"})
		}},
		{"ID3 FMPS half star", func() (int, bool, error) {
			return ratingFromID3v2(realID3v2(t, "0.7"), "", []string{"FMPS"})
		}},
		{"Vorbis RATING half star", func() (int, bool, error) {
			return ratingFromFLAC(makeFLAC(t, "RATING=70"), "", []string{"MusicBee"})
		}},
		{"Vorbis RATING on foobar2000's scale for MusicBee", func() (int, bool, error) {
			return ratingFromFLAC(makeFLAC(t, "RATING=3"), "", []string{"MusicBee"})
		}},
		{"Vorbis RATING out of range for foobar2000", func() (int, bool, error) {
			return ratingFromFLAC(makeFLAC(t, "RATING=7"), "", []string{"foobar2000"})
		}},
		{"MP4 RATE half star for MediaMonkey", func() (int, bool, error) {
			return ratingFromM4A(buildM4A(map[string]string{"RATE": "50"}), "", []string{"MediaMonkey"})
		}},
		{"WMA SharedUserRating out of range", func() (int, bool, error) {
			return ratingFromWMA(buildWMA(t, []wmaDescriptor{{"WM/SharedUserRating", asfTypeDWORD, wmaDWordValue(150)}}), "", []string{"WMP"})
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stars, found, err := tc.parse()
			assert.ErrorIs(t, err, ErrNotWholeStar)
			assert.False(t, found)
			assert.Zero(t, stars)
		})
	}
}

// An empty or 0 value holds no rating: the file is rated 0 stars.
func TestNotWholeStar_ZeroIsNoRating(t *testing.T) {
	cases := []struct {
		name  string
		parse func() (int, bool, error)
	}{
		{"MusicBee POPM 0", func() (int, bool, error) {
			return ratingFromID3v2(makeTagWithPOPM(t, "MusicBee", 0), "", []string{"MusicBee"})
		}},
		{"ID3 FMPS 0.0", func() (int, bool, error) {
			return ratingFromID3v2(realID3v2(t, "0.0"), "", []string{"FMPS"})
		}},
		{"Vorbis RATING 0", func() (int, bool, error) {
			return ratingFromFLAC(makeFLAC(t, "RATING=0"), "", []string{"foobar2000", "MusicBee"})
		}},
		{"WMA SharedUserRating 0", func() (int, bool, error) {
			return ratingFromWMA(buildWMA(t, []wmaDescriptor{{"WM/SharedUserRating", asfTypeDWORD, wmaDWordValue(0)}}), "", []string{"WMP"})
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stars, found, err := tc.parse()
			require.NoError(t, err)
			assert.False(t, found)
			assert.Zero(t, stars)
		})
	}
}

// MediaMonkey's own field wins over an FMPS_Rating in the same file also when
// it holds a half star: the file is rated 3½ stars by MediaMonkey, not 3.
func TestNotWholeStar_MediaMonkeyOwnFieldBeatsFMPS(t *testing.T) {
	fmps := id3v2.UserDefinedTextFrame{Encoding: id3v2.EncodingUTF8, Description: "FMPS_Rating", Value: "0.6"}
	cases := map[string]func() (int, bool, error){
		"MP3 POPM no@email half star": func() (int, bool, error) {
			popm := id3v2.PopularimeterFrame{Email: "no@email", Rating: 186, Counter: big.NewInt(0)}
			return ratingFromID3v2(makeTagWithTXXXAndPOPM(t, fmps, popm), "", []string{"MediaMonkey"})
		},
		"MP4 RATE half star": func() (int, bool, error) {
			return ratingFromM4A(buildM4A(map[string]string{"RATE": "70", "FMPS_Rating": "0.6"}), "", []string{"MediaMonkey"})
		},
		"Vorbis RATING half star": func() (int, bool, error) {
			return ratingFromFLAC(makeFLAC(t, "FMPS_RATING=0.6", "RATING=70"), "", []string{"MediaMonkey"})
		},
	}
	for name, parse := range cases {
		_, found, err := parse()
		assert.ErrorIs(t, err, ErrNotWholeStar, name)
		assert.False(t, found, name)
	}

	// An own field of 0 leaves the FMPS_Rating in place.
	popm := id3v2.PopularimeterFrame{Email: "no@email", Rating: 0, Counter: big.NewInt(0)}
	stars, found, err := ratingFromID3v2(makeTagWithTXXXAndPOPM(t, fmps, popm), "", []string{"MediaMonkey"})
	require.NoError(t, err)
	assert.True(t, found)
	assert.Equal(t, 3, stars)
}

// A whole-star rating from a later source still wins over a half star.
func TestNotWholeStar_LaterWholeStarWins(t *testing.T) {
	stars, found, err := ratingFromFLAC(makeFLAC(t, "RATING=3"), "", []string{"MusicBee", "foobar2000"})
	require.NoError(t, err)
	assert.True(t, found)
	assert.Equal(t, 3, stars)
}

// Only sources in tagOrder count: a half star from a source the user did
// not list leaves the file without a rating.
func TestNotWholeStar_UnlistedSourceIgnored(t *testing.T) {
	_, found, err := ratingFromID3v2(makeTagWithPOPM(t, "MusicBee", 186), "", []string{"FMPS"})
	require.NoError(t, err)
	assert.False(t, found)
}

func TestPickRating_NotWholeStar(t *testing.T) {
	unusable := map[string]bool{"MusicBee": true}
	_, _, err := pickRating([]string{"MusicBee"}, nil, nil, unusable)
	assert.ErrorIs(t, err, ErrNotWholeStar)

	stars, ok, err := pickRating([]string{"MusicBee", "WMP"}, map[string]int{"WMP": 2}, nil, unusable)
	require.NoError(t, err)
	assert.True(t, ok)
	assert.Equal(t, 2, stars)
}

func TestPickRating_RoundActionLaterWholeStarWins(t *testing.T) {
	found := map[string]int{"WMP": 4}
	half := map[string]int{"MusicBee": 7}
	stars, ok, err := pickRatingWithAction(
		[]string{"MusicBee", "WMP"},
		found,
		nil,
		nil,
		half,
		"round_up",
	)
	require.NoError(t, err)
	assert.True(t, ok)
	assert.Equal(t, 4, stars)
}

func TestHalfStar_RoundUpAndDown(t *testing.T) {
	cases := []struct {
		name   string
		parse  func(action string) (int, bool, error)
		action string
		stars  int
	}{
		{"FMPS round down", func(action string) (int, bool, error) {
			return ratingFromID3v2(realID3v2(t, "0.7"), "", []string{"FMPS"}, action)
		}, "round_down", 3},
		{"FMPS round up", func(action string) (int, bool, error) {
			return ratingFromID3v2(realID3v2(t, "0.7"), "", []string{"FMPS"}, action)
		}, "round_up", 4},
		{"MusicBee POPM round down", func(action string) (int, bool, error) {
			return ratingFromID3v2(makeTagWithPOPM(t, "MusicBee", 186), "", []string{"MusicBee"}, action)
		}, "round_down", 3},
		{"MusicBee POPM round up", func(action string) (int, bool, error) {
			return ratingFromID3v2(makeTagWithPOPM(t, "MusicBee", 186), "", []string{"MusicBee"}, action)
		}, "round_up", 4},
		{"Vorbis percent round down", func(action string) (int, bool, error) {
			return ratingFromFLAC(makeFLAC(t, "RATING=70"), "", []string{"MusicBee"}, action)
		}, "round_down", 3},
		{"Vorbis percent round up", func(action string) (int, bool, error) {
			return ratingFromFLAC(makeFLAC(t, "RATING=70"), "", []string{"MusicBee"}, action)
		}, "round_up", 4},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stars, found, err := tc.parse(tc.action)
			require.NoError(t, err)
			assert.True(t, found)
			assert.Equal(t, tc.stars, stars)
		})
	}

	stars, found, err := ratingFromID3v2(makeTagWithPOPM(t, "MusicBee", 13), "", []string{"MusicBee"}, "round_down")
	require.NoError(t, err)
	assert.True(t, found)
	assert.Zero(t, stars)
}
