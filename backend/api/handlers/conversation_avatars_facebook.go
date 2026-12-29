package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"slices"
	"time"

	"golang.org/x/sync/errgroup"

	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pancakelabels"
)

// Graph error codes that refuse the Page as a whole: token, permission or rate
// limit. A person Meta will not describe answers #100 or an empty object.
var facebookProfileRefusals = []int{4, 10, 17, 32, 190, 200, 230, 613, 80001, 80006}

// pancakeAvatarPage is the Page as Pancake knows it, "" for a Page the company
// does not have in Pancake: its customers' IDs are not sent there.
var pancakeAvatarPage = func(ctx context.Context, cfg *config.Config, channel models.Channel) string {
	state, err := pancakelabels.LoadState(db.DB.WithContext(ctx), channel)
	if err != nil {
		log.Printf("[conversation-avatar] pancake state of channel %s: %v", channel.ID, err)
		return ""
	}
	pageID, token := pancakelabels.PageAccess(channel, state, cfg.EncryptionKey)
	if token == "" || !personalZaloUIDPattern.MatchString(pageID) {
		return ""
	}
	return pageID
}

// facebookPeerPhotos finds each Messenger customer's picture: from Pancake for
// a Page the company has there, and from Meta otherwise, which gives it only to
// an app with Business Asset User Profile Access.
func facebookPeerPhotos(ctx context.Context, cfg *config.Config, channel models.Channel, peers []conversationPeer, keep keepPeerPhoto) {
	if !channel.IsActive {
		return
	}
	pancakePage := pancakeAvatarPage(ctx, cfg, channel)
	page, graph := facebookPageAccess(cfg, channel)
	var reads errgroup.Group
	// Pancake allows a Page five calls a second, which staff replies share.
	reads.SetLimit(2)
	for _, peer := range peers {
		reads.Go(func() error {
			var photo string
			var answered, failed bool
			if pancakePage != "" && ctx.Err() == nil && !peerPhotos.isPaused(channel, photosFromPancake) {
				url, status, err := readPancakePhoto(ctx, pancakePage, peer.id)
				switch {
				case status == http.StatusTooManyRequests:
					peerPhotos.pause(channel, photosFromPancake, err)
				case err != nil:
					failed = true
				default:
					photo, answered = url, true
				}
			}
			if photo == "" && graph && ctx.Err() == nil && !peerPhotos.isPaused(channel, photosFromGraph) {
				url, code, err := readFacebookProfilePhoto(ctx, cfg, page, peer.id)
				switch {
				case slices.Contains(facebookProfileRefusals, code):
					peerPhotos.pause(channel, photosFromGraph, fmt.Errorf("facebook api error #%d", code))
				case err != nil:
					failed = true
				default:
					photo, answered = url, true
				}
			}
			switch {
			case photo != "":
				keep(peer, photo, peerPhotoTTL)
			case ctx.Err() != nil:
				// Out of time: ask again with the next request.
			case failed:
				keep(peer, "", peerPhotoRetryTTL)
			case answered:
				keep(peer, "", peerPhotoTTL)
			}
			return nil
		})
	}
	_ = reads.Wait()
}

// pancakeAvatarURL is where Pancake shows the photo of a Page's customer. It
// takes no token and answers with a redirect to the picture itself. Pancake's
// API reference does not list it, so a changed answer only means no photo.
const pancakeAvatarURL = "https://pages.fm/api/v1/pages/%s/avatar/%s"

// readPancakePhoto answers the photo and Pancake's status. An error means it
// did not say whether there is one.
func readPancakePhoto(ctx context.Context, pageID, psid string) (string, int, error) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf(pancakeAvatarURL, url.PathEscape(pageID), url.PathEscape(psid)), nil)
	if err != nil {
		return "", 0, err
	}
	// The same client as the Page pictures: it follows no redirect.
	resp, err := facebookPageAvatars.client.Do(req)
	if err != nil {
		return "", 0, fmt.Errorf("pancake avatar request failed")
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusNotFound:
		return "", resp.StatusCode, nil
	case http.StatusMovedPermanently, http.StatusFound:
		picture, err := url.Parse(resp.Header.Get("Location"))
		if err != nil || picture.Scheme != "https" || picture.User != nil || picture.Hostname() != "content.pancake.vn" {
			return "", resp.StatusCode, nil
		}
		return picture.String(), resp.StatusCode, nil
	}
	return "", resp.StatusCode, fmt.Errorf("pancake avatar answered %d", resp.StatusCode)
}

// readFacebookProfilePhoto answers the photo, or the Graph error code. An error
// means Facebook did not answer, which codes 1 and 2 also say.
func readFacebookProfilePhoto(ctx context.Context, cfg *config.Config, page facebookPage, psid string) (string, int, error) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	query := page.query()
	query.Set("fields", "profile_pic")
	req, err := page.get(ctx, cfg, psid, query)
	if err != nil {
		return "", 0, err
	}
	// The same client as the Page pictures: it follows no redirect.
	resp, err := facebookPageAvatars.client.Do(req)
	if err != nil {
		return "", 0, fmt.Errorf("facebook profile request failed")
	}
	defer resp.Body.Close()
	var profile struct {
		ProfilePic string `json:"profile_pic"`
		Error      *struct {
			Code int `json:"code"`
		} `json:"error"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&profile); err != nil {
		return "", 0, err
	}
	if profile.Error != nil {
		if code := profile.Error.Code; code == 1 || code == 2 {
			return "", code, fmt.Errorf("facebook is unavailable (#%d)", code)
		}
		return "", profile.Error.Code, nil
	}
	if resp.StatusCode != http.StatusOK {
		return "", 0, fmt.Errorf("facebook profile answered %d", resp.StatusCode)
	}
	return facebookPhotoURL(profile.ProfilePic), 0, nil
}
