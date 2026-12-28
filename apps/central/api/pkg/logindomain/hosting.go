package logindomain

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/google/uuid"
	"go.uber.org/zap"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Hosted is what is kept of a host the site serves for a tenant.
type Hosted struct {
	Host string `gorm:"primaryKey"`
	// Managed says Authway added the host to the site. One found there already
	// is an operator's: it is shown, and never taken off.
	Managed   bool
	Status    string
	Message   string
	CheckedAt time.Time
	CreatedAt time.Time
}

// TableName pins the table.
func (Hosted) TableName() string { return "login_domain_hosting" }

// HostingView is how the login screen's hosting stands for a proved host.
type HostingView struct {
	// Status is pending until the host points at Target and has a certificate,
	// unless it shows the login screen from elsewhere already.
	Status string `json:"status"`
	// Target is what the host's CNAME record names.
	Target string `json:"target"`
	// Message is the hosting's reason for a status that is not active.
	Message string `json:"message,omitempty"`
}

// ErrFull: the site has no room for another host, or the tenant has as many as
// one tenant may.
var ErrFull = errors.New("no more login domains can be served")

// Hosting has the deployment's site serve the login screen at every proved
// host, and stop when the proof is gone. Proofs say what the site should
// serve; Reconcile makes it so, and what failed is made good the next time.
type Hosting struct {
	db     *gorm.DB
	proofs *Store
	site   Site
	screen Screen
	target string
	logger *zap.Logger
	// room and perTenant are how many proved hosts there may be, in all and of
	// one tenant: a tenant that proves many names must not use up the site's.
	room, perTenant int
}

// NewHosting returns the Hosting of site, which hosts reach by a CNAME to
// target, and has s keep to the room there is. screen looks at a host the site does not serve.
func (s *Store) NewHosting(site Site, screen Screen, target string, room, perTenant int, logger *zap.Logger) *Hosting {
	s.hosting = &Hosting{db: s.db, proofs: s, site: site, screen: screen, target: target, room: room, perTenant: perTenant, logger: logger}
	return s.hosting
}

// admits answers from db whether tenantID may prove one host more: nil or
// ErrFull.
func (h *Hosting) admits(db *gorm.DB, tenantID uuid.UUID) error {
	if h == nil {
		return nil
	}
	var all, own int64
	if err := db.Model(&Domain{}).Where("proved_at IS NOT NULL").Count(&all).Error; err != nil {
		return err
	}
	if err := db.Model(&Domain{}).Where("proved_at IS NOT NULL AND tenant_id = ?", tenantID).Count(&own).Error; err != nil {
		return err
	}
	if all >= int64(h.room) || own >= int64(h.perTenant) {
		return ErrFull
	}
	return nil
}

// Reconcile has the site serve the hosts that are proved now and no other
// Authway added. A proof due to be read again is read first: a host no flow
// uses must not keep its place at the site for ever.
func (h *Hosting) Reconcile(ctx context.Context) {
	if h == nil {
		return
	}
	var proved []Domain
	if err := h.db.WithContext(ctx).Where("proved_at IS NOT NULL").Find(&proved).Error; err != nil {
		h.logger.Error("Failed to read the proved login domains", zap.Error(err))
		return
	}
	for _, d := range proved {
		if h.proofs.ScreenHost(ctx, d.TenantID, d.Host) != "" {
			h.serve(ctx, d.Host)
		}
	}
	var gone []Hosted
	if err := h.db.WithContext(ctx).Where("NOT EXISTS (SELECT 1 FROM login_domains d WHERE d.host = login_domain_hosting.host AND d.proved_at IS NOT NULL)").Find(&gone).Error; err != nil {
		h.logger.Error("Failed to read the login domains no longer proved", zap.Error(err))
		return
	}
	for _, g := range gone {
		h.drop(ctx, g)
	}
}

// Settle does for one host what Reconcile does for all, when its proof has
// just come or gone.
func (h *Hosting) Settle(ctx context.Context, host string) {
	if h == nil {
		return
	}
	var n int64
	if err := h.db.WithContext(ctx).Model(&Domain{}).Where("host = ? AND proved_at IS NOT NULL", host).Count(&n).Error; err != nil {
		h.logger.Error("Failed to read a login domain", zap.String("host", host), zap.Error(err))
		return
	}
	if n > 0 {
		h.serve(ctx, host)
		return
	}
	var row Hosted
	if err := h.db.WithContext(ctx).First(&row, "host = ?", host).Error; err == nil {
		h.drop(ctx, row)
	}
}

func (h *Hosting) serve(ctx context.Context, host string) {
	var row Hosted
	err := h.db.WithContext(ctx).First(&row, "host = ?", host).Error
	known := err == nil
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		h.logger.Error("Failed to read a login domain's hosting", zap.String("host", host), zap.Error(err))
		return
	}

	stands, err := h.site.Find(ctx, host)
	held := true
	switch {
	case errors.Is(err, errNoSuchHost):
		// Kept as Authway's before it is added: one added and not kept would
		// look like an operator's, and stay for ever.
		row = Hosted{Host: host, Managed: true, Status: hostPending}
		if !h.keep(ctx, row) {
			return
		}
		if stands, err = h.site.Add(ctx, host); err != nil {
			h.logger.Warn("The login screen's hosting did not take a login domain; it is tried again",
				zap.String("host", host), zap.Error(err))
			held = false
			// Its reason may name what is the deployment's own; it is for the log.
			stands = SiteHost{Status: hostFailed, Message: "The hosting did not take the host. It is tried again."}
		}
	case err != nil:
		// Nothing is known to have changed: how it stood last is still the answer.
		h.logger.Warn("The login screen's hosting did not say how a login domain stands",
			zap.String("host", host), zap.Error(err))
		return
	case !known:
		row = Hosted{Host: host, Managed: false}
	case stands.Status == hostFailed && row.Managed:
		if again, err := h.site.Retry(ctx, host); err == nil {
			stands = again
		}
	}
	// Only of a host that has its place at the site: pointing it there later is
	// then all that a move takes.
	if held && stands.Status != hostActive {
		if h.screen.Shows(ctx, host) {
			stands = SiteHost{Status: hostElsewhere}
		} else if ctx.Err() != nil {
			// The look was cut short and says nothing.
			return
		}
	}
	row.Status, row.Message = stands.Status, stands.Message
	h.keep(ctx, row)
}

// keep records row, also when ctx has run out on the site's answer. A host
// that is Authway's stays so: another instance may have added it between this
// one's reading what is kept and its asking the site.
func (h *Hosting) keep(ctx context.Context, row Hosted) bool {
	row.CheckedAt = time.Now()
	columns := []string{"status", "message", "checked_at"}
	if row.Managed {
		columns = append(columns, "managed")
	}
	err := h.db.WithContext(context.WithoutCancel(ctx)).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "host"}},
		DoUpdates: clause.AssignmentColumns(columns),
	}).Create(&row).Error
	if err != nil {
		h.logger.Error("Failed to keep a login domain's hosting", zap.String("host", row.Host), zap.Error(err))
	}
	return err == nil
}

func (h *Hosting) drop(ctx context.Context, row Hosted) {
	if row.Managed {
		if err := h.site.Remove(ctx, row.Host); err != nil {
			h.logger.Warn("The login screen's hosting did not let go of a login domain; it is tried again",
				zap.String("host", row.Host), zap.Error(err))
			return
		}
	}
	if err := h.db.WithContext(context.WithoutCancel(ctx)).Delete(&Hosted{}, "host = ?", row.Host).Error; err != nil {
		h.logger.Error("Failed to forget a login domain's hosting", zap.String("host", row.Host), zap.Error(err))
	}
}

// staleAfter is how old the standing of a host not served yet may be when its
// administrator looks at it.
const staleAfter = 20 * time.Second

// settledAfter is staleAfter for a host that shows the screen from elsewhere:
// nobody waits for it.
const settledAfter = 5 * time.Minute

func (r Hosted) stale() bool {
	switch r.Status {
	case hostActive:
		return false
	case hostElsewhere:
		return time.Since(r.CheckedAt) > settledAfter
	}
	return time.Since(r.CheckedAt) > staleAfter
}

// Views returns how the proved hosts among domains stand, by host. Those not
// served yet are asked after again: whoever looks is waiting for them.
func (h *Hosting) Views(ctx context.Context, domains []Domain) map[string]HostingView {
	if h == nil {
		return nil
	}
	proved := []string{}
	for i := range domains {
		if domains[i].Proved() {
			proved = append(proved, domains[i].Host)
		}
	}
	if len(proved) == 0 {
		return nil
	}
	var rows []Hosted
	read := func() bool {
		rows = nil
		err := h.db.WithContext(ctx).Where("host IN ?", proved).Find(&rows).Error
		if err != nil {
			h.logger.Error("Failed to read the login domains' hosting", zap.Error(err))
		}
		return err == nil
	}
	if !read() {
		return nil
	}
	before := rows
	var asked sync.WaitGroup
	for _, r := range rows {
		if r.stale() {
			asked.Go(func() { h.serve(ctx, r.Host) })
		}
	}
	asked.Wait()
	// Hosts that do not answer may have used ctx up; how they stand is still shown.
	ctx = context.WithoutCancel(ctx)
	if !read() {
		rows = before
	}
	views := make(map[string]HostingView, len(proved))
	for _, host := range proved {
		views[host] = HostingView{Status: hostPending, Target: h.target}
	}
	for _, r := range rows {
		views[r.Host] = HostingView{Status: r.Status, Target: h.target, Message: r.Message}
	}
	return views
}
