package router

import (
	"context"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/controller"
	"github.com/QuantumNous/new-api/ext/maas"
	"github.com/QuantumNous/new-api/ext/maas/httpapi"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
)

func init() {
	httpapi.SetDefaultControlRouteOptions(httpapi.ControlRouteOptions{
		ChannelLister:         listHostChannelsForMaaSAdmin,
		StripeCheckoutCreator: createMaaSOrgStripeCheckout,
	})
	maas.SetDefaultImageJobExecutor(service.ExecuteMaaSImageJob)
	maas.SetDefaultVideoJobExecutors(service.SubmitMaaSVideoJob, service.PollMaaSVideoJob, service.CancelMaaSVideoJob)
	maas.SetDefaultAudioJobExecutor(service.ExecuteMaaSAudioJob)
	maas.SetDefaultJobStatusCacheStore(service.NewRedisJobStatusCacheStore())
}

func listHostChannelsForMaaSAdmin(ctx context.Context, query string, limit int) ([]httpapi.ChannelPickerItem, error) {
	if model.DB == nil {
		return nil, maas.ErrMaaSUnavailable
	}
	if limit <= 0 {
		limit = 100
	}
	if limit > 500 {
		limit = 500
	}

	db := model.DB.WithContext(ctx).Model(&model.Channel{}).Select("id", "name", "type", "status", "models")
	if q := strings.TrimSpace(query); q != "" {
		like := "%" + strings.ToLower(q) + "%"
		if id, err := strconv.Atoi(q); err == nil && id > 0 {
			db = db.Where("id = ? OR LOWER(name) LIKE ? OR LOWER(models) LIKE ?", id, like, like)
		} else {
			db = db.Where("LOWER(name) LIKE ? OR LOWER(models) LIKE ?", like, like)
		}
	}

	var channels []model.Channel
	if err := db.Order("id DESC").Limit(limit).Find(&channels).Error; err != nil {
		return nil, maas.ErrMaaSUnavailable
	}

	items := make([]httpapi.ChannelPickerItem, 0, len(channels))
	for _, ch := range channels {
		models := make([]string, 0)
		for part := range strings.SplitSeq(ch.Models, ",") {
			if m := strings.TrimSpace(part); m != "" {
				models = append(models, m)
			}
		}
		items = append(items, httpapi.ChannelPickerItem{
			ID:     ch.Id,
			Name:   ch.Name,
			Type:   ch.Type,
			Status: ch.Status,
			Models: models,
		})
	}
	return items, nil
}

func createMaaSOrgStripeCheckout(ctx context.Context, input httpapi.StripeCheckoutInput) (*httpapi.StripeCheckoutResult, error) {
	checkoutURL, sessionID, err := controller.CreateMaaSOrgStripeCheckoutSession(
		ctx,
		input.OrganizationPublicID,
		input.OrganizationName,
		input.ActorUserID,
		input.AmountUSD,
		input.SuccessURL,
		input.CancelURL,
	)
	if err != nil {
		return nil, err
	}
	return &httpapi.StripeCheckoutResult{
		CheckoutURL: checkoutURL,
		SessionID:   sessionID,
	}, nil
}
