package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"time"

	"golang.org/x/sync/errgroup"

	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db/models"
)

// Graph error codes that refuse the Page as a whole: token, permission or rate
// limit. A person Meta will not describe answers #100 or an empty object.
var facebookProfileRefusals = []int{4, 10, 17, 32, 190, 200, 230, 613, 80001, 80006}

// facebookPeerPhotos reads each customer's profile picture from Messenger. Meta
// gives it only to an app with Business Asset User Profile Access.
func facebookPeerPhotos(ctx context.Context, cfg *config.Config, channel models.Channel, peers []conversationPeer, keep keepPeerPhoto) {
	if !channel.IsActive || peerPhotos.isPaused(channel) {
		return
	}
	page, ok := facebookPageAccess(cfg, channel)
	if !ok {
		return
	}
	var reads errgroup.Group
	reads.SetLimit(conversationAvatarReads)
	for _, peer := range peers {
		reads.Go(func() error {
			if ctx.Err() != nil || peerPhotos.isPaused(channel) {
				return nil
			}
			url, code, err := readFacebookProfilePhoto(ctx, cfg, page, peer.id)
			switch {
			case slices.Contains(facebookProfileRefusals, code):
				peerPhotos.pause(channel, fmt.Errorf("facebook api error #%d", code))
			case ctx.Err() != nil:
			case err != nil:
				keep(peer, "", peerPhotoRetryTTL)
			default:
				keep(peer, url, peerPhotoTTL)
			}
			return nil
		})
	}
	_ = reads.Wait()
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
