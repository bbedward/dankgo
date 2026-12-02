package lyrics

import (
	"context"
	"net/url"
	"time"
)

const unisonSite = "https://unison.betterlyrics.org"

type unisonSubmitter struct {
	KeyID       string `json:"keyId"`
	DisplayName string `json:"displayName"`
}

type unisonLyric struct {
	Lyrics    string          `json:"lyrics"`
	Format    string          `json:"format"`
	VideoID   string          `json:"videoId"`
	Submitter unisonSubmitter `json:"submitter"`
}

type unisonResponse struct {
	Data unisonLyric `json:"data"`
}

func (c *Client) fetchUnison(ctx context.Context, req Request) (*Lyrics, error) {
	query := req.query("song", "artist", "album", "duration")
	var payload unisonResponse
	if err := c.getJSON(ctx, unisonSite+"/lyrics", query, 8*time.Second, &payload); err != nil {
		return nil, err
	}
	return decodeUnison(payload)
}

func decodeUnison(payload unisonResponse) (*Lyrics, error) {
	parse := ParseLRC
	if payload.Data.Format == "ttml" {
		parse = ParseTTML
	}
	lyrics, err := parse([]byte(payload.Data.Lyrics))
	if err != nil {
		return nil, err
	}
	lyrics.Credit = payload.Data.credit()
	return lyrics, nil
}

func (l unisonLyric) credit() Attribution {
	var credit Attribution
	if l.VideoID != "" {
		credit.URL = unisonSite + "/song/" + url.PathEscape(l.VideoID)
	}
	if l.Submitter.DisplayName == "" {
		return credit
	}
	credit.Contributor = l.Submitter.DisplayName
	if l.Submitter.KeyID != "" {
		credit.ContributorURL = unisonSite + "/curator/" + url.PathEscape(l.Submitter.KeyID)
	}
	return credit
}
