//go:build !tinygo

package scanner

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/bogem/id3v2/v2"
	"github.com/navidrome/navidrome/plugins/pdk/go/host"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

// writeEmptyID3MP3At writes an MP3 whose ID3v2 tag holds a title but no
// rating, followed by a few bytes standing in for the audio frames.
func writeEmptyID3MP3At(t *testing.T, dir, name string) string {
	t.Helper()
	tag := id3v2.NewEmptyTag()
	tag.SetTitle("No rating")
	var buf bytes.Buffer
	_, err := tag.WriteTo(&buf)
	require.NoError(t, err)
	buf.Write([]byte{0xFF, 0xFB, 0x90, 0x64, 0, 0, 0, 0})

	path := filepath.Join(dir, name)
	require.NoError(t, os.WriteFile(path, buf.Bytes(), 0o644))
	return path
}

func TestProcessSong_SkipsAlreadyRated(t *testing.T) {
	resetSubsonicMock(t)

	tally := &syncTally{}
	song := subsonicSong{
		ID:         "song-1",
		Title:      "Already rated",
		Suffix:     "mp3",
		UserRating: 5,
	}

	processSong(
		UserConfig{Username: "alice", SkipAlreadyRated: true, RatingTagOrder: DefaultTagOrder},
		PluginConfig{},
		song,
		time.Time{},
		songFile{},
		false,
		tally,
	)

	assert.Equal(t, 1, tally.skippedRated)
	host.SubsonicAPIMock.AssertNotCalled(t, "Call", "setRating?id=song-1&rating=0&u=alice")
	host.SubsonicAPIMock.AssertNotCalled(t, "Call", "setRating?id=song-1&rating=5&u=alice")
}

func TestProcessSong_UnlocatedFileCountsUnreadable(t *testing.T) {
	resetSubsonicMock(t)

	tally := &syncTally{}
	song := subsonicSong{
		ID:     "song-2",
		Title:  "Missing file",
		Suffix: "mp3",
	}

	processSong(
		UserConfig{Username: "alice", RatingTagOrder: DefaultTagOrder},
		PluginConfig{},
		song,
		time.Time{},
		songFile{reason: "Navidrome returned no track for this song ID"},
		false,
		tally,
	)

	assert.Equal(t, 1, tally.skippedUnreadable)
	host.SubsonicAPIMock.AssertNotCalled(t, "Call", "setRating?id=song-2&rating=0&u=alice")
}

func TestProcessSong_ClearsRatingWhenUntaggedAndAllowed(t *testing.T) {
	resetSubsonicMock(t)

	dir := t.TempDir()
	path := writeEmptyID3MP3At(t, dir, "song.mp3")
	file := songFile{path: path, found: true}

	host.SubsonicAPIMock.On("Call", "setRating?id=song-3&rating=0&u=alice").
		Return(`{"subsonic-response":{"status":"ok"}}`, nil)

	tally := &syncTally{}
	song := subsonicSong{
		ID:         "song-3",
		Title:      "Needs clearing",
		Suffix:     "mp3",
		UserRating: 3,
	}

	processSong(
		UserConfig{
			Username:              "alice",
			ClearRatingIfUntagged: true,
			RatingTagOrder:        DefaultTagOrder,
		},
		PluginConfig{},
		song,
		time.Time{},
		file,
		false,
		tally,
	)

	assert.Equal(t, 1, tally.cleared)
	host.SubsonicAPIMock.AssertExpectations(t)
}

func TestProcessSong_DryRunWouldRateTaggedFile(t *testing.T) {
	resetSubsonicMock(t)

	dir := t.TempDir()
	path := writeFMPSFileAt(t, dir, "song.mp3", "0.6")
	file := songFile{path: path, found: true}

	tally := &syncTally{}
	song := subsonicSong{
		ID:     "song-4",
		Title:  "Would rate",
		Suffix: "mp3",
	}

	processSong(
		UserConfig{Username: "alice", RatingTagOrder: []string{"MediaMonkey"}},
		PluginConfig{DryRun: true},
		song,
		time.Time{},
		file,
		false,
		tally,
	)

	assert.Equal(t, 1, tally.wouldRate)
	host.SubsonicAPIMock.AssertNotCalled(t, "Call", "setRating?id=song-4&rating=3&u=alice")
}

// A renamed/moved file keeps its old mtime, but Navidrome imports it as a new
// song. Incremental sync must still read it instead of counting it unchanged.
func TestProcessSong_IncrementalProcessesNewlyAddedSongWithOldMTime(t *testing.T) {
	resetSubsonicMock(t)

	dir := t.TempDir()
	path := writeFMPSFileAt(t, dir, "renamed.mp3", "0.6")
	threshold := time.Now().Add(-time.Hour)
	old := threshold.Add(-24 * time.Hour)
	require.NoError(t, os.Chtimes(path, old, old))
	file := songFile{path: path, found: true}

	tally := &syncTally{}
	song := subsonicSong{
		ID:      "song-5",
		Title:   "Renamed",
		Suffix:  "mp3",
		Created: threshold.Add(time.Minute).UTC().Format(time.RFC3339Nano),
	}

	processSong(
		UserConfig{Username: "alice", RatingTagOrder: []string{"MediaMonkey"}},
		PluginConfig{DryRun: true},
		song,
		threshold,
		file,
		false,
		tally,
	)

	assert.Equal(t, 0, tally.skippedUnchanged)
	assert.Equal(t, 1, tally.wouldRate)
}

func TestProcessSong_IncrementalSkipsOldSongWithOldMTime(t *testing.T) {
	resetSubsonicMock(t)

	threshold := time.Now().Add(-time.Hour)
	old := threshold.Add(-24 * time.Hour)
	path := writeFMPSFileAt(t, t.TempDir(), "old.mp3", "0.6")
	require.NoError(t, os.Chtimes(path, old, old))
	file := songFile{path: path, found: true}

	for _, created := range []string{"", "not-a-date", old.UTC().Format(time.RFC3339Nano)} {
		tally := &syncTally{}
		song := subsonicSong{ID: "song-6", Title: "Old", Suffix: "mp3", Created: created}

		processSong(
			UserConfig{Username: "alice", RatingTagOrder: DefaultTagOrder},
			PluginConfig{},
			song,
			threshold,
			file,
			false,
			tally,
		)

		assert.Equal(t, 1, tally.skippedUnchanged, "created=%q", created)
	}
}

// The incremental check stats the file itself; a file that cannot be stat'ed
// is unreadable, never unchanged or untagged.
func TestProcessSong_IncrementalUnstattableFileCountsUnreadable(t *testing.T) {
	resetSubsonicMock(t)

	tally := &syncTally{}
	processSong(
		UserConfig{Username: "alice", ClearRatingIfUntagged: true, RatingTagOrder: DefaultTagOrder},
		PluginConfig{},
		subsonicSong{ID: "song-10", Title: "Gone", Suffix: "mp3", UserRating: 3},
		time.Now().Add(-time.Hour),
		songFile{path: filepath.Join(t.TempDir(), "gone.mp3"), found: true},
		false,
		tally,
	)

	assert.Equal(t, 1, tally.skippedUnreadable)
	host.SubsonicAPIMock.AssertNotCalled(t, "Call", mock.Anything)
}

// An untagged song Navidrome has no rating for needs no clearing call. With
// clearing on, the file's 0 stars equal Navidrome's 0: the same rating.
// With clearing off, the file's missing rating is simply not used.
func TestProcessSong_UntaggedAndUnratedIsNotCleared(t *testing.T) {
	for _, clear := range []bool{true, false} {
		resetSubsonicMock(t)
		path := writeEmptyID3MP3At(t, t.TempDir(), "song.mp3")
		file := songFile{path: path, found: true}

		tally := &syncTally{}
		processSong(
			UserConfig{Username: "alice", ClearRatingIfUntagged: clear, RatingTagOrder: DefaultTagOrder},
			PluginConfig{},
			subsonicSong{ID: "song-7", Title: "Unrated", Suffix: "mp3"},
			time.Time{},
			file,
			false,
			tally,
		)

		if clear {
			assert.Equal(t, 1, tally.skippedSameRating, "clear on")
			assert.Zero(t, tally.skippedNoTag, "clear on")
		} else {
			assert.Equal(t, 1, tally.skippedNoTag, "clear off")
			assert.Zero(t, tally.skippedSameRating, "clear off")
		}
		assert.Zero(t, tally.cleared)
		host.SubsonicAPIMock.AssertNotCalled(t, "Call", "setRating?id=song-7&rating=0&u=alice")
	}
}

// A file rating equal to the Navidrome rating is not written again, also in
// a dry run.
func TestProcessSong_SameRatingIsNotWrittenAgain(t *testing.T) {
	resetSubsonicMock(t)
	path := writeFMPSFileAt(t, t.TempDir(), "song.mp3", "0.6") // 3 stars
	file := songFile{path: path, found: true}
	song := subsonicSong{ID: "song-8", Title: "Same", Suffix: "mp3", UserRating: 3}

	for _, dryRun := range []bool{false, true} {
		tally := &syncTally{}
		processSong(
			UserConfig{Username: "alice", RatingTagOrder: []string{"FMPS"}},
			PluginConfig{DryRun: dryRun},
			song,
			time.Time{},
			file,
			false,
			tally,
		)
		assert.Equal(t, 1, tally.skippedSameRating, "dryRun=%v", dryRun)
		assert.Equal(t, 0, tally.rated+tally.wouldRate, "dryRun=%v", dryRun)
	}
	host.SubsonicAPIMock.AssertNotCalled(t, "Call", "setRating?id=song-8&rating=3&u=alice")
}

// A different Navidrome rating is still overwritten when skip_already_rated
// is off.
func TestProcessSong_DifferentRatingIsOverwritten(t *testing.T) {
	resetSubsonicMock(t)
	path := writeFMPSFileAt(t, t.TempDir(), "song.mp3", "0.6") // 3 stars
	file := songFile{path: path, found: true}
	host.SubsonicAPIMock.On("Call", "setRating?id=song-9&rating=3&u=alice").
		Return(`{"subsonic-response":{"status":"ok"}}`, nil)

	tally := &syncTally{}
	processSong(
		UserConfig{Username: "alice", RatingTagOrder: []string{"FMPS"}},
		PluginConfig{},
		subsonicSong{ID: "song-9", Title: "Changed", Suffix: "mp3", UserRating: 5},
		time.Time{},
		file,
		false,
		tally,
	)

	assert.Equal(t, 1, tally.rated)
	host.SubsonicAPIMock.AssertExpectations(t)
}

// A file rated with a half star is rated, not untagged: clear_rating_if_untagged
// must leave the Navidrome rating alone.
func TestProcessSong_HalfStarIsNeverCleared(t *testing.T) {
	resetSubsonicMock(t)

	dir := t.TempDir()
	path := writeFMPSFileAt(t, dir, "song.mp3", "0.7")
	file := songFile{path: path, found: true}

	tally := &syncTally{}
	song := subsonicSong{ID: "song-9", Title: "Three and a half", Suffix: "mp3", UserRating: 4}
	processSong(UserConfig{Username: "alice", ClearRatingIfUntagged: true, RatingTagOrder: []string{"FMPS"}},
		PluginConfig{}, song, time.Time{}, file, false, tally)

	assert.Equal(t, 1, tally.skippedNotWholeStar)
	assert.Zero(t, tally.cleared)
	host.SubsonicAPIMock.AssertNotCalled(t, "Call", mock.Anything)
}

func TestProcessSong_HalfStarRoundUpAndDown(t *testing.T) {
	dir := t.TempDir()
	path := writeFMPSFileAt(t, dir, "song.mp3", "0.7")
	file := songFile{path: path, found: true}

	for _, tc := range []struct {
		action string
		stars  int
	}{
		{"round_down", 3},
		{"round_up", 4},
	} {
		t.Run(tc.action, func(t *testing.T) {
			resetSubsonicMock(t)
			host.SubsonicAPIMock.On("Call", mock.MatchedBy(func(uri string) bool {
				return uri == "setRating?id=song-half&rating="+fmt.Sprint(tc.stars)+"&u=alice"
			})).Return(`{"subsonic-response":{"status":"ok"}}`, nil)

			tally := &syncTally{}
			processSong(
				UserConfig{Username: "alice", HalfRatingAction: tc.action, RatingTagOrder: []string{"FMPS"}},
				PluginConfig{},
				subsonicSong{ID: "song-half", Title: "Three and a half", Suffix: "mp3", UserRating: 5},
				time.Time{},
				file,
				false,
				tally,
			)

			assert.Equal(t, 1, tally.rated)
			host.SubsonicAPIMock.AssertExpectations(t)
		})
	}
}
