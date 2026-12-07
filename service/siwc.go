package service

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relay/channel/siwc"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func SIWCHTTPClient(settings dto.ChannelSettings) (*http.Client, error) {
	client, err := GetHttpClientWithProxySettings(settings.Proxy, settings)
	if err != nil {
		return nil, err
	}
	copy := *client
	copy.Timeout = 20 * time.Second
	copy.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &copy, nil
}

func parseSIWCKey(raw string) (siwc.Credentials, error) {
	var cred siwc.Credentials
	if raw == "" {
		return cred, nil
	}
	if err := common.UnmarshalJsonStr(raw, &cred); err != nil {
		return cred, errors.New("invalid SIWC credential")
	}
	return cred, nil
}

// SIWCChannelToken reloads the persisted record so a stale relay cache never
// attempts to reuse a rotating refresh token. rejected is set only after 401.
func SIWCChannelToken(ctx context.Context, id int, rejected string) (string, error) {
	clientFor := func(ctx context.Context, cred *siwc.Credentials, settings dto.ChannelSettings) error {
		client, err := SIWCHTTPClient(settings)
		if err != nil {
			return err
		}
		return cred.Refresh(ctx, client, siwc.TokenURL)
	}
	return siwcChannelToken(ctx, model.DB, id, rejected, clientFor)
}

func siwcChannelToken(ctx context.Context, db *gorm.DB, id int, rejected string, refresh func(context.Context, *siwc.Credentials, dto.ChannelSettings) error) (string, error) {
	db = db.Session(&gorm.Session{Logger: logger.Discard})
	var ch model.Channel
	where := db.WithContext(ctx).Where("id = ? AND type = ?", id, constant.ChannelTypeSIWC)
	if err := where.Take(&ch).Error; err != nil {
		return "", err
	}
	cred, err := parseSIWCKey(ch.Key)
	if err != nil {
		return "", err
	}
	if !cred.Authorized() {
		return "", siwc.ErrSignInRequired
	}
	usable := func() bool {
		now := time.Now().Unix()
		return cred.AccessToken != rejected && cred.ExpiresAt > now && (cred.ExpiresAt > now+60 || cred.EarliestRefreshAt > now)
	}
	if usable() {
		return cred.AccessToken, nil
	}

	// Once rotation starts, persist its result even if the caller disconnects.
	// A write before reading serializes refreshes across processes, including
	// SQLite, where SELECT FOR UPDATE does not acquire a write lock.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 25*time.Second)
	defer cancel()
	var refreshErr error
	err = db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		row := tx.Model(&model.Channel{}).Where("id = ? AND type = ?", id, constant.ChannelTypeSIWC)
		if err := row.UpdateColumn("id", gorm.Expr("id")).Error; err != nil {
			return err
		}
		ch = model.Channel{}
		if err := tx.Where("id = ? AND type = ?", id, constant.ChannelTypeSIWC).Take(&ch).Error; err != nil {
			return err
		}
		cred, err = parseSIWCKey(ch.Key)
		if err != nil {
			return err
		}
		if !cred.Authorized() {
			return siwc.ErrSignInRequired
		}
		if usable() {
			return nil
		}
		refreshErr = refresh(ctx, &cred, ch.GetSetting())
		if refreshErr != nil {
			if !errors.Is(refreshErr, siwc.ErrSignInRequired) {
				return refreshErr
			}
			cred.AccessToken, cred.RefreshToken, cred.Scope, cred.ExpiresAt = "", "", "", 0
		}
		raw, err := common.Marshal(cred)
		if err != nil {
			return err
		}
		return row.UpdateColumn("key", string(raw)).Error
	})
	if err != nil {
		return "", err
	}
	if refreshErr != nil {
		return "", refreshErr
	}
	return cred.AccessToken, nil
}

func FetchSIWCChannelModels(ctx context.Context, ch *model.Channel) ([]string, error) {
	client, err := SIWCHTTPClient(ch.GetSetting())
	if err != nil {
		return nil, err
	}
	token, err := SIWCChannelToken(ctx, ch.Id, "")
	if err != nil {
		return nil, err
	}
	for attempt := 0; attempt < 2; attempt++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, siwc.Resource+"/models", nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "Bearer "+token)
		resp, err := client.Do(req)
		if err != nil {
			return nil, err
		}
		if resp.StatusCode == http.StatusUnauthorized && attempt == 0 {
			resp.Body.Close()
			token, err = SIWCChannelToken(ctx, ch.Id, token)
			if err != nil {
				return nil, err
			}
			continue
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("SIWC model list returned HTTP %d", resp.StatusCode)
		}
		var result struct {
			Models []struct {
				Slug       string `json:"slug"`
				Visibility string `json:"visibility"`
			} `json:"models"`
		}
		if err := common.DecodeJson(io.LimitReader(resp.Body, 4<<20), &result); err != nil {
			return nil, errors.New("invalid SIWC model list")
		}
		if result.Models == nil {
			return nil, errors.New("missing SIWC model catalog")
		}
		models := make([]string, 0, len(result.Models))
		for _, m := range result.Models {
			if m.Visibility == "list" && m.Slug != "" {
				models = append(models, m.Slug)
			}
		}
		return models, nil
	}
	return nil, siwc.ErrSignInRequired
}
