package engine

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"Recurbate/playlist"
	"Recurbate/playlist/resolution"
	"Recurbate/tools"
)

// ErrKind classifies why a video could not be resolved.
type ErrKind int

const (
	KindOther ErrKind = iota
	KindCookie
	KindWait
	KindCloudflare
	KindNetwork // the site could not be reached at all
)

// ResolveError is returned by Resolve.
type ResolveError struct {
	Kind ErrKind
	Err  error
}

func (e *ResolveError) Error() string {
	switch e.Kind {
	case KindCloudflare:
		return fmt.Sprintf("The site refused the request (%v)", e.Err)
	case KindNetwork:
		return fmt.Sprintf("Could not reach the site: %v", e.Err)
	case KindCookie:
		return "Please log in: the cookie is missing or has expired"
	case KindWait:
		return "Daily view limit used"
	}
	if e.Err != nil {
		return e.Err.Error()
	}
	return "unknown error"
}
func (e *ResolveError) Unwrap() error { return e.Err }

// Resolved is the result of resolving a video page into its segment list.
// The links are used until the site refuses them; then the page is read again.
type Resolved struct {
	Playlist    playlist.Playlist
	PlaylistURL string
	Server      string  // host the segments are downloaded from
	Duration    float64 // length of the video in seconds, from the playlist (0 = not stated)
}

var (
	regexVideoId   = regexp.MustCompile(`([\d]*)/play`)
	regexToken     = regexp.MustCompile(`window\.token = "([^"]+)"`)
	regexRequestId = regexp.MustCompile(`window\.requestId = "([^"]+)"`)
)

func firstMatch(re *regexp.Regexp, text, what string) (string, error) {
	matches := re.FindStringSubmatch(text)
	if len(matches) > 1 {
		return matches[1], nil
	}
	return "", fmt.Errorf("%s not found", what)
}

// download with the original retry settings: 3 retries, 10s timeout (+30s per
// failure), 200ms between tries.
func (e *Env) get(url string, header map[string]string) ([]byte, error) {
	data, code, err := tools.RequestRetry(e.ctx(), url, 3, func(error) {
		e.warn("request failed, retrying...")
	}, []int{200}, 30, 200*time.Millisecond, 10, header, nil, "GET")
	if err != nil && code != 0 && code != 200 {
		err = &StatusError{Code: code, Body: string(data)}
	}
	return data, err
}

// netErr wraps a failed request as a ResolveError unless the download was
// cancelled, in which case the context error is returned untouched. An
// answer such as 403 or a Cloudflare page is KindCloudflare, a request that
// got no answer at all is KindNetwork; anything else is kind.
func (e *Env) netErr(kind ErrKind, err error) error {
	if cerr := e.ctx().Err(); cerr != nil {
		return cerr
	}
	var re *ResolveError
	if errors.As(err, &re) {
		return err
	}
	var se *StatusError
	switch {
	case errors.As(err, &se):
		if se.Blocked() {
			kind = KindCloudflare
		}
	default:
		kind = KindNetwork
	}
	return &ResolveError{Kind: kind, Err: err}
}

// Resolve takes a video page URL and returns its segment list
// (the original Parse()).
func Resolve(env *Env, videoURL string) (*Resolved, error) {
	if err := env.ctx().Err(); err != nil {
		return nil, err
	}
	origin := originOf(videoURL)
	// getting webpage
	env.log("Downloading page")
	htmldata, err := env.get(videoURL, tools.FormatedHeader(env.Header, "", origin, tools.HTML_HEADER, nil))
	if err != nil {
		return nil, env.netErr(KindOther, err)
	}
	html := string(htmldata)
	// determine video ID, unique page token and request ID
	id, err := firstMatch(regexVideoId, videoURL, "video id match")
	if err != nil {
		return nil, &ResolveError{Kind: KindOther, Err: err}
	}
	token, err := firstMatch(regexToken, html, "video TOKEN")
	if err != nil {
		return nil, &ResolveError{Kind: KindOther, Err: err}
	}
	requestId, err := firstMatch(regexRequestId, html, "requestId match")
	if err != nil {
		return nil, &ResolveError{Kind: KindOther, Err: err}
	}
	// parse api url
	parts := strings.Split(videoURL, "/")
	if len(parts) < 3 {
		return nil, &ResolveError{Kind: KindOther, Err: fmt.Errorf("wrong url format")}
	}
	apiUrl := strings.Join(parts[:3], "/") + "/api/video/" + id + "?parent-request=" + requestId
	// request api
	env.log("Getting link to playlist")
	apidata, err := env.get(apiUrl, tools.FormatedHeader(env.Header, videoURL, origin, tools.API_PLAYLIST_HEADER, &token))
	if err != nil {
		return nil, env.netErr(KindOther, err)
	}
	api := string(apidata)
	key := strings.TrimSpace(api)
	// since the site's update the answer is JSON, with the HTML in "player"
	var reply struct {
		Reason *string `json:"reason"`
		Player string  `json:"player"`
	}
	if json.Unmarshal(apidata, &reply) == nil {
		api = reply.Player
		if reply.Reason != nil {
			key = *reply.Reason
		}
	}
	// continue based on response from api
	switch key {
	case "shall_subscribe":
		return nil, &ResolveError{Kind: KindWait}
	case "shall_signin":
		return nil, &ResolveError{Kind: KindCookie}
	case "wrong_token":
		return nil, &ResolveError{Kind: KindOther, Err: fmt.Errorf("wrong token")}
	}
	// search for m3u8 link from api response
	playlistUrl, err := tools.SearchString(api, `<source src="`, `"`)
	if err != nil {
		return nil, &ResolveError{Kind: KindOther, Err: err}
	}
	playlistUrl = strings.ReplaceAll(playlistUrl, "amp;", "")
	env.log("Downloading playlist")
	return env.playlist(origin, playlistUrl)
}

// FromPlaylist fetches a video's playlist again from its address, without the
// page (no cookie): with the server in the address changed, the video comes
// from that server (Change server to…).
func FromPlaylist(env *Env, videoURL, playlistURL string) (*Resolved, error) {
	if err := env.ctx().Err(); err != nil {
		return nil, err
	}
	return env.playlist(originOf(videoURL), playlistURL)
}

// playlist downloads the m3u8 at playlistUrl (and the one for the chosen
// resolution if it lists several) and turns it into the segment list.
func (e *Env) playlist(origin, playlistUrl string) (*Resolved, error) {
	playlistData, err := e.get(playlistUrl, tools.FormatedHeader(e.Header, "", origin, tools.PLAYLIST_HEADER, nil))
	if err != nil {
		return nil, e.netErr(KindOther, err)
	}
	// determine url prefix for playlist entries
	prefix := playlistUrl[:strings.LastIndex(playlistUrl, "/")+1]
	// if playlist contains resolution selection
	playlistData, err = e.resolutionPlaylist(playlistData, prefix, origin)
	if err != nil {
		return nil, e.netErr(KindOther, err)
	}
	return resolved(e.warn, playlistData, playlistUrl)
}

// Saved rebuilds a video's links from a playlist saved earlier (its text and the
// address it came from), so a row can download without reading its page again.
func Saved(m3u8 []byte, playlistURL string) (*Resolved, error) {
	return resolved(func(string) {}, m3u8, playlistURL)
}

// resolved turns playlist text into the segment list: entries are made full
// links (a saved playlist already has them), and the length and server read.
func resolved(warn func(string), playlistData []byte, playlistUrl string) (*Resolved, error) {
	prefix := playlistUrl[:strings.LastIndex(playlistUrl, "/")+1]
	// add prefix to playlist
	playlistLines := strings.Split(string(playlistData), "\n")
	for i, line := range playlistLines {
		line = strings.TrimRight(line, "\r")
		playlistLines[i] = line
		if len(line) < 2 || line[0] == '#' {
			continue
		}
		if !strings.Contains(line, prefix) {
			playlistLines[i] = prefix + line
		}
	}
	duration := playlistSeconds(playlistLines)
	pl, err := playlist.New(func(werr error) { warn(werr.Error()) }, []byte(strings.Join(playlistLines, "\n")), playlistUrl)
	if err != nil {
		return nil, &ResolveError{Kind: KindOther, Err: err}
	}
	res := &Resolved{Playlist: pl, PlaylistURL: playlistUrl, Duration: duration}
	if server, serr := pl.PlaylistOrigin(); serr == nil {
		res.Server = server
	} else {
		warn(serr.Error())
	}
	return res, nil
}

// If playlist contains list of resolutions, return the maximum Resolution playlist
func (e *Env) resolutionPlaylist(playlistData []byte, prefix, origin string) ([]byte, error) {
	playlistRef := string(playlistData)
	if strings.Contains(playlistRef, "EXT-X-STREAM-INF") {
		playlists, err := resolution.New(playlistRef, prefix)
		if err != nil {
			return nil, &ResolveError{Kind: KindOther, Err: err}
		}
		playlistUrl := playlists.Max(e.maxRes())
		if playlistUrl == "" {
			return nil, &ResolveError{Kind: KindOther, Err: errors.New("no playlist found for the available resolutions")}
		}
		playlistData, err = e.get(playlistUrl, tools.FormatedHeader(e.Header, "", origin, tools.PLAYLIST_HEADER, nil))
		if err != nil {
			return nil, err
		}
	}
	return playlistData, nil
}

// playlistSeconds is the length of the video in seconds: the #EXTINF lengths
// of the segments that get downloaded (the first and the last entry of a
// playlist are dropped, as in playlist.New), 0 when the playlist states none.
func playlistSeconds(lines []string) float64 {
	var segs []float64
	var pending float64
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "#EXTINF:") {
			rest := strings.TrimPrefix(line, "#EXTINF:")
			if i := strings.IndexByte(rest, ','); i >= 0 {
				rest = rest[:i]
			}
			if v, err := strconv.ParseFloat(strings.TrimSpace(rest), 64); err == nil && v > 0 {
				pending = v
			}
			continue
		}
		if len(line) < 2 || line[0] == '#' {
			continue
		}
		segs = append(segs, pending)
		pending = 0
	}
	if len(segs) >= 2 {
		segs = segs[1 : len(segs)-1]
	}
	var total float64
	for _, v := range segs {
		total += v
	}
	return total
}
