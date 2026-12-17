package dropship

import (
	"context"
	"errors"
	"sort"
	"sync"
	"time"

	"github.com/vietbui/chat-quality-agent/notifications"
)

// A customer group is reached on a messaging surface: a Zalo OA, a personal
// Zalo account, or whatever channel is added next. Shipping only knows the
// group (its channel and chat id); each surface knows how to deliver there.
// A shipment never needs a group: the customer code is what ties it to a
// customer, and a group only decides where its notices go.

// NoticeTarget is one notice to one customer group.
type NoticeTarget struct {
	TenantID     string
	ChannelID    string
	CRMGroupID   string
	ZaloGroupID  string
	CustomerCode string
	// Priced: the notice shows money (debt, VietQR). A group whose owner
	// gets prices privately must not receive it.
	Priced bool
	// DeliveryID is stable for the notice, so a surface that keeps receipts
	// never delivers it twice.
	DeliveryID string
	At         time.Time
}

// GroupSurface delivers shipment notices on one kind of channel. Ready says,
// before anything is sent, whether the group can be reached now (a notice
// that is not ready waits and is tried again). The send calls return the
// delivered message's id; after a send error the notice is never resent.
type GroupSurface interface {
	Ready(ctx context.Context, to NoticeTarget) error
	SendText(ctx context.Context, to NoticeTarget, text string) (string, error)
	SendImage(ctx context.Context, to NoticeTarget, png []byte, filename, caption string) (string, error)
}

// GroupReadiness is optional. A surface that can tell, without sending,
// which of its groups would take a notice now (keyed by CRM group id) lets
// the form warn before staff pick a group whose notices would only wait.
type GroupReadiness interface {
	ReadyGroups(ctx context.Context, tenant string, groups []NoticeTarget) map[string]bool
}

// markReadiness asks each surface that can tell which listed groups are
// ready. Groups on other surfaces count as ready.
func markReadiness(ctx context.Context, tenant string, groups []GroupView) {
	bySurface := map[string][]NoticeTarget{}
	for _, group := range groups {
		bySurface[group.Surface] = append(bySurface[group.Surface], NoticeTarget{
			TenantID: tenant, ChannelID: group.channelID, CRMGroupID: group.ID, ZaloGroupID: group.chatID, At: time.Now(),
		})
	}
	ready := map[string]bool{}
	for kind, targets := range bySurface {
		surface, ok := groupSurface(kind)
		checker, can := surface.(GroupReadiness)
		if !ok || !can {
			for _, target := range targets {
				ready[target.CRMGroupID] = true
			}
			continue
		}
		for id, yes := range checker.ReadyGroups(ctx, tenant, targets) {
			ready[id] = yes
		}
	}
	for i := range groups {
		groups[i].Ready = ready[groups[i].ID]
	}
}

var (
	surfaceMu sync.RWMutex
	surfaces  = map[string]GroupSurface{"zalo_oa": oaSurface{}}
)

// RegisterGroupSurface makes groups on channels of this type usable for
// shipping notices. A channel package registers its surface at start-up.
func RegisterGroupSurface(channelType string, surface GroupSurface) {
	surfaceMu.Lock()
	defer surfaceMu.Unlock()
	if surface == nil {
		delete(surfaces, channelType)
		return
	}
	surfaces[channelType] = surface
}

func groupSurface(channelType string) (GroupSurface, bool) {
	surfaceMu.RLock()
	defer surfaceMu.RUnlock()
	surface, ok := surfaces[channelType]
	return surface, ok
}

// surfaceTypes lists the channel types a shipping notice can reach.
func surfaceTypes() []string {
	surfaceMu.RLock()
	defer surfaceMu.RUnlock()
	types := make([]string, 0, len(surfaces))
	for key := range surfaces {
		types = append(types, key)
	}
	sort.Strings(types)
	return types
}

var errSurfaceTarget = errors.New("notice target changed")

// oaSurface sends through the group's Zalo OA.
type oaSurface struct{}

func (oaSurface) notifier(to NoticeTarget) (*notifications.ZaloNotifier, error) {
	notifier, err := notifications.BuildZaloGroupNotifier(to.TenantID, to.ChannelID, to.CRMGroupID)
	if err != nil {
		return nil, err
	}
	if notifier.ZaloGroupID() != to.ZaloGroupID {
		return nil, errSurfaceTarget
	}
	return notifier, nil
}

func (s oaSurface) Ready(_ context.Context, to NoticeTarget) error {
	_, err := s.notifier(to)
	return err
}

func (s oaSurface) SendText(ctx context.Context, to NoticeTarget, text string) (string, error) {
	notifier, err := s.notifier(to)
	if err != nil {
		return "", err
	}
	return notifier.SendTrackedText(ctx, text)
}

func (s oaSurface) SendImage(ctx context.Context, to NoticeTarget, png []byte, filename, _ string) (string, error) {
	notifier, err := s.notifier(to)
	if err != nil {
		return "", err
	}
	return notifier.SendTrackedImage(ctx, png, filename)
}
