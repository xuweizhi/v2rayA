package service

import (
	"context"

	"github.com/v2rayA/v2rayA/kernel/v2ray"
	"github.com/v2rayA/v2rayA/kernel/v2ray/asset/dat"
)

// Keep download outside the publication lock. The template, process and
// recovery snapshot must all refer to the same set of members and settings.
func UpdateGFWList(ctx context.Context, link string) (string, error) {
	return dat.WithSiteUpdate(ctx, link, true, func(c *dat.SiteCandidate) error {
		return WithMembershipLock(func() error { return v2ray.ProcessManager.ActivateSite(ctx, c) })
	})
}
