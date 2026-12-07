package controller

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relay/channel/siwc"
	"github.com/QuantumNous/new-api/service"
	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

type siwcLogin struct {
	auth      *siwc.Authorization
	channelID int
	clientID  string
	hostID    string
	subject   string
	savedKey  [32]byte
	redirect  string
	expires   time.Time
}

var siwcPending = struct {
	sync.Mutex
	logins map[int]siwcLogin
}{logins: make(map[int]siwcLogin)}

func siwcLoginChannel(c *gin.Context) (*model.Channel, error) {
	c.Header("Cache-Control", "no-store")
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		return nil, errors.New("invalid channel ID")
	}
	ch, err := model.GetChannelById(id, true)
	if err != nil || ch.Type != constant.ChannelTypeSIWC || ch.ChannelInfo.IsMultiKey {
		return nil, errors.New("SIWC channel not found")
	}
	return ch, nil
}

func StartSIWCLogin(c *gin.Context) {
	ch, err := siwcLoginChannel(c)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	var input struct {
		Port int `json:"port"`
	}
	if err := c.ShouldBindJSON(&input); err != nil || input.Port < 0 || input.Port > 65535 {
		common.ApiError(c, errors.New("invalid loopback port"))
		return
	}
	if input.Port == 0 {
		input.Port = 1455
	}
	redirect := "http://127.0.0.1:" + strconv.Itoa(input.Port) + "/auth/callback"

	var cred siwc.Credentials
	if ch.Key != "" && common.UnmarshalJsonStr(ch.Key, &cred) != nil {
		common.ApiError(c, errors.New("invalid saved SIWC registration"))
		return
	}
	if cred.HostID == "" {
		cred.HostID = "urn:uuid:" + uuid.NewString()
		raw, err := common.Marshal(cred)
		if err != nil {
			common.ApiError(c, err)
			return
		}
		if err := saveSIWCKey(ch, string(raw)); err != nil {
			common.ApiError(c, err)
			return
		}
		ch.Key = string(raw)
	}
	clientID := cred.ClientID
	if clientID == "" {
		clientID = siwc.DynamicClient
	}
	auth, err := siwc.NewAuthorizationForClient(siwc.AuthorizeURL, redirect, cred.HostID, "New API", clientID)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	now := time.Now()
	siwcPending.Lock()
	for userID, pending := range siwcPending.logins {
		if !pending.expires.After(now) {
			delete(siwcPending.logins, userID)
		}
	}
	siwcPending.logins[c.GetInt("id")] = siwcLogin{auth: auth, channelID: ch.Id, clientID: clientID, hostID: cred.HostID, subject: cred.Subject, savedKey: sha256.Sum256([]byte(ch.Key)), redirect: redirect, expires: now.Add(10 * time.Minute)}
	siwcPending.Unlock()
	common.ApiSuccess(c, gin.H{"url": auth.URL, "redirect_uri": redirect})
}

func parseSIWCCallback(raw string, login siwcLogin) (string, string, error) {
	callback, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || callback.User != nil || callback.Fragment != "" || callback.Scheme+"://"+callback.Host+callback.EscapedPath() != login.redirect {
		return "", "", errors.New("invalid SIWC callback URL")
	}
	q, err := url.ParseQuery(callback.RawQuery)
	if err != nil || len(q["state"]) != 1 || subtle.ConstantTimeCompare([]byte(q.Get("state")), []byte(login.auth.State)) != 1 {
		return "", "", errors.New("SIWC callback does not match this sign-in")
	}
	if q.Get("error") != "" {
		return "", "", errors.New("ChatGPT sign-in was declined")
	}
	if len(q["code"]) != 1 || q.Get("code") == "" || len(q["client_id"]) > 1 {
		return "", "", errors.New("incomplete SIWC callback")
	}
	id := q.Get("client_id")
	if login.clientID == siwc.DynamicClient {
		if id == "" || id == siwc.DynamicClient {
			return "", "", errors.New("SIWC registration did not issue a client ID")
		}
	} else {
		if id != "" && id != login.clientID {
			return "", "", errors.New("SIWC callback returned a different client ID")
		}
		id = login.clientID
	}
	return q.Get("code"), id, nil
}

func CompleteSIWCLogin(c *gin.Context) {
	ch, err := siwcLoginChannel(c)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	var body struct {
		Callback string `json:"callback_url"`
	}
	if err := c.ShouldBindJSON(&body); err != nil || len(body.Callback) > 16384 {
		common.ApiError(c, errors.New("invalid SIWC completion request"))
		return
	}
	userID := c.GetInt("id")
	siwcPending.Lock()
	pending, ok := siwcPending.logins[userID]
	if !ok || pending.channelID != ch.Id || !pending.expires.After(time.Now()) {
		siwcPending.Unlock()
		common.ApiError(c, errors.New("SIWC sign-in expired; start again"))
		return
	}
	code, clientID, err := parseSIWCCallback(body.Callback, pending)
	if err == nil {
		delete(siwcPending.logins, userID)
	}
	siwcPending.Unlock()
	if err != nil {
		common.ApiError(c, err)
		return
	}
	if sha256.Sum256([]byte(ch.Key)) != pending.savedKey {
		// An ordinary token rotation is allowed while the browser is open.
		var current siwc.Credentials
		if common.UnmarshalJsonStr(ch.Key, &current) != nil || current.ClientID != pending.clientID || current.HostID != pending.hostID || current.Subject != pending.subject {
			common.ApiError(c, errors.New("SIWC registration changed; start again"))
			return
		}
	}
	client, err := service.SIWCHTTPClient(ch.GetSetting())
	if err != nil {
		common.ApiError(c, err)
		return
	}
	ctx, cancel := context.WithTimeout(oidc.ClientContext(c.Request.Context(), client), 45*time.Second)
	defer cancel()
	provider, err := oidc.NewProvider(ctx, siwc.Issuer)
	if err != nil {
		common.ApiError(c, errors.New("could not discover ChatGPT authorization provider"))
		return
	}
	cred, err := siwc.Exchange(ctx, provider, client, siwc.TokenURL, pending.redirect, code, clientID, pending.auth)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	if pending.subject != "" && cred.Subject != pending.subject {
		common.ApiError(c, errors.New("sign in with the ChatGPT account already bound to this channel"))
		return
	}
	cred.HostID = pending.hostID
	raw, err := common.Marshal(cred)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	if err := saveSIWCKey(ch, string(raw)); err != nil {
		common.ApiError(c, err)
		return
	}
	model.InitChannelCache()
	common.ApiSuccess(c, gin.H{"expires_at": cred.ExpiresAt})
}

func saveSIWCKey(ch *model.Channel, next string) error {
	res := model.DB.Session(&gorm.Session{Logger: logger.Discard}).Model(&model.Channel{}).Where("id = ? AND type = ?", ch.Id, constant.ChannelTypeSIWC).
		Where(map[string]any{"key": ch.Key}).UpdateColumn("key", next)
	if res.Error != nil {
		return errors.New("could not save SIWC credentials")
	}
	if res.RowsAffected != 1 {
		return errors.New("SIWC credentials changed; start sign-in again")
	}
	return nil
}
