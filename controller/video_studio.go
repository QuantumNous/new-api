package controller

import (
	"bytes"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/billing_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/gin-gonic/gin"
)

const studioPlugin = "ctmoai-seedance"
const studioOrigin = "https://video.ctmoai.com"
const studioUploadLimit = 32 << 20

func videoError(c *gin.Context, status int, message string) {
	c.AbortWithStatusJSON(status, gin.H{"success": false, "message": message})
}

func VideoSession(c *gin.Context) {
	if c.GetBool("use_access_token") || (c.FullPath() == "/pg/tasks/:key" && c.Param("key") != studioPlugin) {
		videoError(c, 403, "Video session required")
		return
	}
	user, err := model.GetUserCache(c.GetInt("id"))
	if err != nil || user.Status != common.UserStatusEnabled {
		videoError(c, 403, "User unavailable")
		return
	}
	user.WriteContext(c)
	if c.Request.Method == http.MethodPost {
		group := c.Query("group")
		if !service.IsUserSelectableGroup(user.Group, group) {
			videoError(c, 403, "Group unavailable")
			return
		}
		common.SetContextKey(c, constant.ContextKeyUsingGroup, group)
		_ = middleware.SetupContextForToken(c, &model.Token{UserId: user.Id, Name: "video-creation", Group: group})
	}
	c.Next()
}

type studioCapability struct {
	ID               string   `json:"id"`
	Durations        []int    `json:"durations_seconds"`
	Ratios           []string `json:"ratios"`
	Resolutions      []string `json:"resolutions"`
	MaxImages        int      `json:"max_images"`
	MaxVideos        int      `json:"max_videos"`
	MaxAudios        int      `json:"max_audios"`
	MaxVideoDuration int      `json:"max_video_duration_seconds"`
}

type studioModel struct {
	studioCapability
	Group  string                 `json:"group"`
	Quotes map[string]map[int]int `json:"quotes"`
}

// Only forward the selected channel's credential to the documented origin.
func studioRequest(c *gin.Context, ch *model.Channel, endpoint, contentType string, body io.Reader, result any) error {
	settings := ch.GetSetting()
	if ch.Type != constant.ChannelTypeTaskPlugin || settings.TaskPluginKey != studioPlugin || strings.TrimSuffix(ch.GetBaseURL(), "/") != studioOrigin || ch.Status != common.ChannelStatusEnabled {
		return errors.New("video channel unavailable")
	}
	client, err := service.GetHttpClientWithProxySettings(settings.Proxy, settings)
	if err != nil {
		return err
	}
	key, _, keyErr := ch.GetNextEnabledKey()
	if keyErr != nil || strings.TrimSpace(key) == "" {
		return errors.New("video channel unavailable")
	}
	method := http.MethodGet
	limited := *client
	limited.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	limited.Timeout = 10 * time.Second
	if body != nil {
		method = http.MethodPost
		limited.Timeout = 90 * time.Second
	}
	req, err := http.NewRequestWithContext(c.Request.Context(), method, studioOrigin+endpoint, body)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+key)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	resp, err := limited.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return errors.New("video provider unavailable")
	}
	return common.DecodeJson(io.LimitReader(resp.Body, 2<<20), result)
}

func studioQuotes(name, upstream string, cap studioCapability, ratio float64, schema map[string]jsplugin.UsageFieldSchema) map[string]map[int]int {
	quotes := map[string]map[int]int{}
	expr, override, exists := billing_setting.ResolveTaskBillingExpr(studioPlugin, name, upstream)
	if exists && (!billing_setting.TaskExprCompatible(expr, schema) || !billing_setting.TaskPriceExpr(expr, override, false) || billingexpr.UsesFixedPricing(expr)) {
		return quotes
	}
	price, ok := ratio_setting.GetModelPrice(name, false)
	if !ok {
		price, ok = ratio_setting.GetDefaultModelPriceMap()[name]
	}
	if !exists && (!ok || billing_setting.GetBillingMode(name) == billing_setting.BillingModeTieredExpr) {
		return quotes
	}
	resolutions := cap.Resolutions
	if len(resolutions) == 0 {
		resolutions = []string{""}
	}
	for _, r := range resolutions {
		quotes[r] = map[int]int{}
		for _, sec := range cap.Durations {
			if !exists {
				if q, err := common.QuotaFromFloatStrict(price * common.QuotaPerUnit * ratio); err == nil {
					quotes[r][sec] = q
				}
				continue
			}
			facts := map[string]any{"seconds": sec, "tasks": 1}
			if _, has := schema["requests"]; has {
				facts["requests"] = 1
			}
			if _, has := schema["resolution"]; has {
				facts["resolution"] = r
			}
			cost, _, err := billingexpr.RunExprWithRequest(expr, billingexpr.TokenParams{}, billingexpr.RequestInput{Usage: facts})
			if err == nil && cost >= 0 {
				q, clamp := common.QuotaRoundChecked(cost * common.QuotaPerUnit * ratio)
				if clamp == nil {
					quotes[r][sec] = q
				}
			}
		}
	}
	return quotes
}

func studioChannels(c *gin.Context) ([]model.Ability, map[int]*model.Channel, error) {
	userGroup := common.GetContextKeyString(c, constant.ContextKeyUserGroup)
	var groups []string
	for g := range service.GetUserUsableGroups(userGroup) {
		if service.IsUserSelectableGroup(userGroup, g) && (c.Request.Method == http.MethodGet || c.Query("group") == g) {
			groups = append(groups, g)
		}
	}
	var abilities []model.Ability
	query := model.DB.Model(&model.Ability{}).Where(map[string]any{"group": groups, "enabled": true}).Where("channel_id IN (?)", model.DB.Model(&model.Channel{}).Select("id").Where("type = ? AND status = ?", constant.ChannelTypeTaskPlugin, common.ChannelStatusEnabled))
	if c.Request.Method == http.MethodPost {
		query = query.Where("model = ?", c.Query("model"))
	}
	if err := query.Order("priority DESC, channel_id, model").Find(&abilities).Error; err != nil {
		return nil, nil, err
	}
	var ids []int
	for _, a := range abilities {
		if !slices.Contains(ids, a.ChannelId) {
			ids = append(ids, a.ChannelId)
		}
	}
	channels, err := model.GetChannelsByIds(ids)
	valid := map[int]*model.Channel{}
	for _, ch := range channels {
		if ch.GetSetting().TaskPluginKey == studioPlugin && strings.TrimSuffix(ch.GetBaseURL(), "/") == studioOrigin {
			valid[ch.Id] = ch
		}
	}
	return abilities, valid, err
}

func studioCatalog(c *gin.Context, ch *model.Channel) (map[string]studioCapability, error) {
	var list struct {
		Data []struct {
			studioCapability
			Resolution any `json:"resolution"`
		} `json:"data"`
	}
	if err := studioRequest(c, ch, "/v1/models", "", nil, &list); err != nil {
		return nil, err
	}
	caps := map[string]studioCapability{}
	for _, entry := range list.Data {
		cap := entry.studioCapability
		if len(cap.Durations) == 0 || len(cap.Durations) > 128 || len(cap.Ratios) == 0 || slices.ContainsFunc(cap.Durations, func(s int) bool { return s < 1 || s > 3600 }) {
			continue
		}
		if len(cap.Resolutions) == 0 {
			switch r := entry.Resolution.(type) {
			case string:
				if r != "" {
					cap.Resolutions = []string{r}
				}
			case []any:
				for _, v := range r {
					if s, ok := v.(string); ok && s != "" {
						cap.Resolutions = append(cap.Resolutions, s)
					}
				}
			}
		}
		if len(cap.Resolutions) <= 16 {
			caps[cap.ID] = cap
		}
	}
	return caps, nil
}

func VideoModels(c *gin.Context) {
	result := []studioModel{}
	plugin, ok := jsplugin.DefaultRegistry.Get(studioPlugin)
	if !ok {
		common.ApiSuccess(c, result)
		return
	}
	abilities, channels, err := studioChannels(c)
	if err != nil {
		videoError(c, 500, "Video models unavailable")
		return
	}
	catalogs := map[int]map[string]studioCapability{}
	seen := map[[2]string]bool{}
	failed := false
	for _, a := range abilities {
		ch := channels[a.ChannelId]
		key := [2]string{a.Group, a.Model}
		if ch == nil || seen[key] {
			continue
		}
		if _, loaded := catalogs[ch.Id]; !loaded {
			catalogs[ch.Id], err = studioCatalog(c, ch)
			if err != nil {
				failed = true
				continue
			}
		}
		info := &relaycommon.RelayInfo{OriginModelName: a.Model, ChannelMeta: &relaycommon.ChannelMeta{UpstreamModelName: a.Model}}
		c.Set("model_mapping", ch.GetModelMapping())
		if helper.ModelMappedHelper(c, info, nil) != nil {
			continue
		}
		upstream := info.UpstreamModelName
		cap, found := catalogs[ch.Id][upstream]
		if !found || (!slices.Contains(plugin.Meta.Models, upstream) && !slices.Contains(plugin.Meta.Models, a.Model)) {
			continue
		}
		schema, _ := plugin.Meta.UsageForModels(upstream, a.Model)
		if field, has := schema["resolution"]; has {
			var supported []string
			for _, size := range cap.Resolutions {
				r := strings.ToLower(strings.TrimSpace(size))
				if slices.Contains(field.Enum, r) {
					supported = append(supported, r)
				}
			}
			if len(supported) == 0 {
				continue
			}
			cap.Resolutions = supported
		}
		cap.ID = a.Model
		ratio := service.GetUserGroupRatio(common.GetContextKeyString(c, constant.ContextKeyUserGroup), a.Group)
		result = append(result, studioModel{cap, a.Group, studioQuotes(a.Model, upstream, cap, ratio, schema)})
		seen[key] = true
	}
	if failed && len(result) == 0 {
		videoError(c, 502, "Video models unavailable")
		return
	}
	common.ApiSuccess(c, result)
}

func VideoUpload(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, studioUploadLimit+(64<<10))
	if err := c.Request.ParseMultipartForm(2 << 20); err != nil {
		videoError(c, 400, "Invalid upload or file too large")
		return
	}
	defer c.Request.MultipartForm.RemoveAll()
	file, header, err := c.Request.FormFile("file")
	if err != nil {
		videoError(c, 400, "File required")
		return
	}
	defer file.Close()
	if header.Size <= 0 || header.Size > studioUploadLimit {
		videoError(c, 413, "Invalid file size")
		return
	}
	var sample [512]byte
	n, err := file.Read(sample[:])
	if err != nil && err != io.EOF {
		videoError(c, 400, "Invalid file")
		return
	}
	mime := http.DetectContentType(sample[:n])
	kind := c.PostForm("type")
	formats := map[string]struct{ kind, suffix string }{
		"image/jpeg": {"images", "jpg"}, "image/png": {"images", "png"}, "image/webp": {"images", "webp"},
		"video/mp4": {"videos", "mp4"}, "video/webm": {"videos", "webm"},
		"audio/mpeg": {"audios", "mp3"}, "audio/wave": {"audios", "wav"}, "application/ogg": {"audios", "ogg"},
	}
	format, supported := formats[mime]
	if !supported || format.kind != kind {
		videoError(c, 400, "Unsupported media type")
		return
	}
	abilities, channels, err := studioChannels(c)
	if err != nil {
		videoError(c, 500, "Video models unavailable")
		return
	}
	var channel *model.Channel
	for _, a := range abilities {
		if channels[a.ChannelId] != nil {
			channel = channels[a.ChannelId]
			break
		}
	}
	if channel == nil {
		videoError(c, 403, "Model unavailable")
		return
	}
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	if err = form.WriteField("type", kind); err == nil {
		var part io.Writer
		part, err = form.CreatePart(textproto.MIMEHeader{
			"Content-Disposition": {`form-data; name="file"; filename="reference.` + format.suffix + `"`},
			"Content-Type":        {mime},
		})
		if err == nil {
			_, err = part.Write(sample[:n])
		}
		if err == nil {
			_, err = io.Copy(part, file)
		}
	}
	if err != nil || form.Close() != nil {
		videoError(c, 400, "Invalid file")
		return
	}
	var uploaded struct {
		URL string `json:"url"`
	}
	err = studioRequest(c, channel, "/api/sd-media/upload", form.FormDataContentType(), &body, &uploaded)
	u, parseErr := url.Parse(uploaded.URL)
	if err != nil || parseErr != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Fragment != "" || len(uploaded.URL) > 4096 {
		videoError(c, 502, "Media upload failed")
		return
	}
	common.ApiSuccess(c, uploaded)
}
