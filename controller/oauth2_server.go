package controller

import (
	"crypto/subtle"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/gin-gonic/gin"
	"golang.org/x/oauth2"
	"gorm.io/gorm"
)

const (
	oauth2AuthorizationCodeTTL = 3 * time.Minute
	oauth2MaxTokenNameRunes    = 50
	oauth2MaxExpireDays        = 3650
	oauth2MaxStateBytes        = 2048
	oauth2DecisionBodyLimit    = 16 * 1024
	oauth2TokenBodyLimit       = 64 * 1024
)

var errOAuth2ServerUnavailable = errors.New("oauth2 server unavailable")

type oauth2AuthorizationCodePayload struct {
	ClientID            string `json:"client_id"`
	RedirectURI         string `json:"redirect_uri"`
	CodeChallenge       string `json:"code_challenge"`
	CodeChallengeMethod string `json:"code_challenge_method"`
	Scope               string `json:"scope"`
	TokenName           string `json:"token_name"`
	TokenGroup          string `json:"token_group"`
	ExpiredTime         int64  `json:"expired_time"`
	IssuedTokenID       int    `json:"issued_token_id"`
}

type oauth2AuthorizeRequestParams struct {
	ClientID            string
	RedirectURI         string
	ResponseType        string
	CodeChallenge       string
	CodeChallengeMethod string
	Scope               string
	State               string
}

type oauth2ValidatedAuthorizeRequest struct {
	client              system_setting.OAuth2ServerClient
	redirectURI         string
	scopes              []string
	scope               string
	state               string
	codeChallenge       string
	codeChallengeMethod string
	issuer              string
	settings            system_setting.OAuth2ServerSettings
}

type oauth2AuthorizeTokenOptions struct {
	Name        string `json:"name"`
	Group       string `json:"group"`
	ExpiredTime *int64 `json:"expired_time"`
}

type oauth2AuthorizeDecisionRequest struct {
	ClientID            string                       `json:"client_id"`
	RedirectURI         string                       `json:"redirect_uri"`
	ResponseType        string                       `json:"response_type"`
	CodeChallenge       string                       `json:"code_challenge"`
	CodeChallengeMethod string                       `json:"code_challenge_method"`
	Scope               string                       `json:"scope"`
	State               string                       `json:"state"`
	Decision            string                       `json:"decision"`
	Token               *oauth2AuthorizeTokenOptions `json:"token"`
}

func loadOAuth2ServerConfig() (system_setting.OAuth2ServerSettings, []system_setting.OAuth2ServerClient, string, error) {
	settings := system_setting.GetOAuth2ServerSettings()
	if settings.DefaultTokenExpireDays < 0 || settings.DefaultTokenExpireDays > oauth2MaxExpireDays {
		return system_setting.OAuth2ServerSettings{}, nil, "", errOAuth2ServerUnavailable
	}
	issuer, err := system_setting.ResolveOAuth2Issuer(settings.Issuer)
	if err != nil {
		return system_setting.OAuth2ServerSettings{}, nil, "", errOAuth2ServerUnavailable
	}
	clients, err := system_setting.ValidateOAuth2ClientsJSON(settings.Clients)
	if err != nil || len(clients) == 0 {
		return system_setting.OAuth2ServerSettings{}, nil, "", errOAuth2ServerUnavailable
	}
	return settings, clients, issuer, nil
}

func findOAuth2Client(clients []system_setting.OAuth2ServerClient, clientID string) (system_setting.OAuth2ServerClient, bool) {
	for i := range clients {
		if clients[i].ClientID == clientID {
			return clients[i], true
		}
	}
	return system_setting.OAuth2ServerClient{}, false
}

func oauth2DefaultTokenExpireDays(settings system_setting.OAuth2ServerSettings) int {
	if settings.DefaultTokenExpireDays == 0 && !settings.AllowNeverExpire {
		return 30
	}
	return settings.DefaultTokenExpireDays
}

func truncateOAuth2TokenName(name string) string {
	runes := []rune(name)
	if len(runes) > oauth2MaxTokenNameRunes {
		return string(runes[:oauth2MaxTokenNameRunes])
	}
	return name
}

func OAuth2ServerMetadata(c *gin.Context) {
	middleware.SetOAuth2SecurityHeaders(c)
	_, clients, issuer, err := loadOAuth2ServerConfig()
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "not_found"})
		return
	}
	scopeSet := make(map[string]struct{})
	for i := range clients {
		for _, scope := range clients[i].Scopes {
			scopeSet[scope] = struct{}{}
		}
	}
	scopes := make([]string, 0, len(scopeSet))
	for scope := range scopeSet {
		scopes = append(scopes, scope)
	}
	slices.Sort(scopes)
	c.JSON(http.StatusOK, gin.H{
		"issuer":                                         issuer,
		"authorization_endpoint":                         issuer + "/oauth2/authorize",
		"token_endpoint":                                 issuer + "/oauth2/token",
		"response_types_supported":                       []string{"code"},
		"grant_types_supported":                          []string{"authorization_code"},
		"code_challenge_methods_supported":               []string{"S256"},
		"token_endpoint_auth_methods_supported":          []string{"none"},
		"authorization_response_iss_parameter_supported": true,
		"scopes_supported":                               scopes,
	})
}

func OAuth2ServerAuthorizeInfo(c *gin.Context) {
	middleware.SetOAuth2SecurityHeaders(c)
	identity, ok := requireBrowserSession(c)
	if !ok {
		return
	}
	if _, ok = requireOAuth2EnabledUser(c, identity.UserID); !ok {
		return
	}
	if hasDuplicateOAuth2QueryParams(c.Request) {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Duplicate OAuth2 authorization parameter."))
		return
	}
	params := oauth2AuthorizeRequestParams{
		ClientID:            c.Query("client_id"),
		RedirectURI:         c.Query("redirect_uri"),
		ResponseType:        c.Query("response_type"),
		CodeChallenge:       c.Query("code_challenge"),
		CodeChallengeMethod: c.Query("code_challenge_method"),
		Scope:               c.Query("scope"),
		State:               c.Query("state"),
	}
	validated, ok := validateOAuth2AuthorizeRequest(c, params)
	if !ok {
		return
	}
	tokenName := truncateOAuth2TokenName(validated.client.Name)
	common.ApiSuccess(c, gin.H{
		"client": gin.H{
			"id":   validated.client.ClientID,
			"name": validated.client.Name,
		},
		"redirect_uri": validated.redirectURI,
		"scopes":       validated.scopes,
		"state":        validated.state,
		"defaults": gin.H{
			"token_name":          tokenName,
			"token_group":         "",
			"default_expire_days": oauth2DefaultTokenExpireDays(validated.settings),
			"allow_never_expire":  validated.settings.AllowNeverExpire,
		},
	})
}

func OAuth2ServerAuthorizeDecision(c *gin.Context) {
	middleware.SetOAuth2SecurityHeaders(c)
	identity, ok := requireBrowserSession(c)
	if !ok {
		return
	}
	user, ok := requireOAuth2EnabledUser(c, identity.UserID)
	if !ok {
		return
	}
	_, _, issuer, _ := loadOAuth2ServerConfig()
	originAllowed, matchedOrigin := oauth2OriginAllowed(c.Request, issuer)
	if !originAllowed || !oauth2FetchSiteAllowed(c.Request, matchedOrigin) {
		writeOAuth2OriginForbidden(c)
		return
	}
	body, err := io.ReadAll(io.LimitReader(c.Request.Body, oauth2DecisionBodyLimit+1))
	if err != nil {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid parameters"))
		return
	}
	if len(body) > oauth2DecisionBodyLimit {
		common.ApiErrorStatus(c, http.StatusRequestEntityTooLarge, common.NewMessage("Request body is too large."))
		return
	}
	var request oauth2AuthorizeDecisionRequest
	if err := common.Unmarshal(body, &request); err != nil {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid parameters"))
		return
	}
	params := oauth2AuthorizeRequestParams{
		ClientID:            request.ClientID,
		RedirectURI:         request.RedirectURI,
		ResponseType:        request.ResponseType,
		CodeChallenge:       request.CodeChallenge,
		CodeChallengeMethod: request.CodeChallengeMethod,
		Scope:               request.Scope,
		State:               request.State,
	}
	validated, ok := validateOAuth2AuthorizeRequest(c, params)
	if !ok {
		return
	}
	decision := strings.TrimSpace(request.Decision)
	switch decision {
	case "deny":
		recordOAuth2Audit(c, identity.UserID, c.GetInt("role"), "oauth2.authorize_denied", map[string]any{
			"client_id": validated.client.ClientID,
			"scope":     validated.scope,
		}, true, http.StatusOK)
		common.ApiSuccess(c, gin.H{
			"redirect_url": buildOAuth2ErrorRedirect(validated.redirectURI, "access_denied", "The user denied the request.", validated.state, validated.issuer),
		})
	case "approve":
		var options oauth2AuthorizeTokenOptions
		if request.Token != nil {
			options = *request.Token
		}
		name := strings.TrimSpace(options.Name)
		if name == "" {
			name = truncateOAuth2TokenName(validated.client.Name)
		}
		if nameLength := utf8.RuneCountInString(name); nameLength < 1 || nameLength > oauth2MaxTokenNameRunes {
			common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Token name must be 1 to 50 characters"))
			return
		}
		group := strings.TrimSpace(options.Group)
		if group == "auto" || (group != "" && !service.IsUserSelectableGroup(user.Group, group)) {
			common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Token group is unavailable or unauthorized"))
			return
		}
		now := common.GetTimestamp()
		var expiredTime int64
		if options.ExpiredTime == nil {
			days := oauth2DefaultTokenExpireDays(validated.settings)
			if days == 0 {
				expiredTime = -1
			} else {
				expiredTime = now + int64(days)*86400
			}
		} else {
			expiredTime = *options.ExpiredTime
			if expiredTime == -1 {
				if !validated.settings.AllowNeverExpire {
					common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Never-expiring tokens are disabled"))
					return
				}
			} else if expiredTime <= now || expiredTime > now+int64(oauth2MaxExpireDays)*86400 {
				common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Token expiry time is invalid"))
				return
			}
		}
		maxTokens := operation_setting.GetMaxUserTokens()
		count, err := model.CountUserTokens(user.Id)
		if err != nil {
			common.ApiErrorStatus(c, http.StatusInternalServerError, common.NewMessage("Failed to create authorization code"))
			return
		}
		if int(count) >= maxTokens {
			common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Maximum number of tokens reached ({{max}})", map[string]any{"max": maxTokens}))
			return
		}
		payload := oauth2AuthorizationCodePayload{
			ClientID:            validated.client.ClientID,
			RedirectURI:         validated.redirectURI,
			CodeChallenge:       validated.codeChallenge,
			CodeChallengeMethod: validated.codeChallengeMethod,
			Scope:               validated.scope,
			TokenName:           name,
			TokenGroup:          group,
			ExpiredTime:         expiredTime,
		}
		encoded, err := common.Marshal(payload)
		if err != nil {
			common.ApiErrorStatus(c, http.StatusInternalServerError, common.NewMessage("Failed to create authorization code"))
			return
		}
		rawCode, _, err := model.CreateAuthFlow(model.AuthFlowCreate{
			Purpose:   model.AuthFlowPurposeOAuth2Code,
			Provider:  validated.client.ClientID,
			Intent:    "code",
			UserId:    identity.UserID,
			SessionId: identity.SessionID,
			Payload:   string(encoded),
			ExpiresAt: time.Now().Add(oauth2AuthorizationCodeTTL),
		})
		if err != nil {
			common.ApiErrorStatus(c, http.StatusInternalServerError, common.NewMessage("Failed to create authorization code"))
			return
		}
		recordOAuth2Audit(c, identity.UserID, c.GetInt("role"), "oauth2.authorize_approved", map[string]any{
			"client_id": validated.client.ClientID,
			"scope":     validated.scope,
		}, true, http.StatusOK)
		common.ApiSuccess(c, gin.H{
			"redirect_url": buildOAuth2SuccessRedirect(validated.redirectURI, rawCode, validated.state, validated.issuer),
		})
	default:
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid authorization decision"))
	}
}

func OAuth2ServerToken(c *gin.Context) {
	middleware.SetOAuth2SecurityHeaders(c)
	settings, clients, _, err := loadOAuth2ServerConfig()
	if err != nil {
		writeOAuth2TokenError(c, http.StatusBadRequest, "invalid_request", "OAuth2 authorization server is not configured.")
		return
	}
	mediaType, _, err := mime.ParseMediaType(c.GetHeader("Content-Type"))
	if err != nil || mediaType != "application/x-www-form-urlencoded" {
		writeOAuth2TokenError(c, http.StatusBadRequest, "invalid_request", "Content-Type must be application/x-www-form-urlencoded.")
		return
	}
	body, err := io.ReadAll(io.LimitReader(c.Request.Body, oauth2TokenBodyLimit+1))
	if err != nil {
		writeOAuth2TokenError(c, http.StatusBadRequest, "invalid_request", "Invalid form body.")
		return
	}
	if len(body) > oauth2TokenBodyLimit {
		writeOAuth2TokenError(c, http.StatusRequestEntityTooLarge, "invalid_request", "Request body is too large.")
		return
	}
	values, err := url.ParseQuery(string(body))
	if err != nil {
		writeOAuth2TokenError(c, http.StatusBadRequest, "invalid_request", "Invalid form body.")
		return
	}
	for _, key := range []string{"grant_type", "code", "redirect_uri", "code_verifier", "client_id", "client_secret"} {
		if len(values[key]) > 1 {
			writeOAuth2TokenError(c, http.StatusBadRequest, "invalid_request", "Duplicate token parameter.")
			return
		}
	}
	if values.Get("grant_type") != "authorization_code" {
		writeOAuth2TokenError(c, http.StatusBadRequest, "unsupported_grant_type", "Only the authorization_code grant type is supported.")
		return
	}
	clientSecret := values.Get("client_secret")
	authHeader := strings.TrimSpace(c.GetHeader("Authorization"))
	if clientSecret != "" || strings.HasPrefix(strings.ToLower(authHeader), "basic ") {
		writeOAuth2TokenError(c, http.StatusUnauthorized, "invalid_client", "Client secret authentication is not supported.")
		return
	}
	code := values.Get("code")
	redirectURI := values.Get("redirect_uri")
	codeVerifier := values.Get("code_verifier")
	clientID := values.Get("client_id")
	if code == "" || redirectURI == "" || codeVerifier == "" || clientID == "" {
		writeOAuth2TokenError(c, http.StatusBadRequest, "invalid_request", "Missing required token parameter.")
		return
	}
	client, ok := findOAuth2Client(clients, clientID)
	if !ok || !client.Public {
		writeOAuth2TokenError(c, http.StatusUnauthorized, "invalid_client", "Unknown OAuth2 client.")
		return
	}
	const invalidGrantDescription = "The authorization code is invalid, expired, or has already been used."
	var (
		burnReason    string
		failureReason string
		payload       oauth2AuthorizationCodePayload
		token         *model.Token
		auditUserID   int
		auditRole     int
	)
	now := common.GetTimestamp()
	_, err = model.ConsumeAuthFlowWithAction(code, model.AuthFlowMatch{Purpose: model.AuthFlowPurposeOAuth2Code}, func(tx *gorm.DB, flow *model.AuthFlow) error {
		auditUserID = flow.UserId
		if err := common.UnmarshalJsonStr(flow.Payload, &payload); err != nil {
			burnReason = "invalid_code_payload"
			return model.ErrAuthFlowBurn
		}
		if payload.ClientID != clientID || payload.RedirectURI != redirectURI {
			burnReason = "client_or_redirect_mismatch"
			return model.ErrAuthFlowBurn
		}
		if payload.CodeChallengeMethod != "S256" {
			burnReason = "pkce_method_invalid"
			return model.ErrAuthFlowBurn
		}
		if !isValidPKCEVerifier(codeVerifier) || subtle.ConstantTimeCompare([]byte(oauth2.S256ChallengeFromVerifier(codeVerifier)), []byte(payload.CodeChallenge)) != 1 {
			burnReason = "pkce_verification_failed"
			return model.ErrAuthFlowBurn
		}
		var candidate model.User
		if err := tx.Omit("password", "access_token").First(&candidate, "id = ?", flow.UserId).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				burnReason = "user_unavailable"
				return model.ErrAuthFlowBurn
			}
			failureReason = "user_lookup_failed"
			return err
		}
		auditRole = candidate.Role
		if candidate.Status != common.UserStatusEnabled {
			burnReason = "user_unavailable"
			return model.ErrAuthFlowBurn
		}
		if payload.ExpiredTime == -1 {
			if !settings.AllowNeverExpire {
				burnReason = "token_expiry_invalid"
				return model.ErrAuthFlowBurn
			}
		} else if payload.ExpiredTime <= now {
			burnReason = "token_expiry_invalid"
			return model.ErrAuthFlowBurn
		}
		if payload.TokenGroup != "" && !service.IsUserSelectableGroup(candidate.Group, payload.TokenGroup) {
			burnReason = "group_unavailable"
			return model.ErrAuthFlowBurn
		}
		maxTokens := operation_setting.GetMaxUserTokens()
		var count int64
		if err := tx.Model(&model.Token{}).Where("user_id = ?", flow.UserId).Count(&count).Error; err != nil {
			failureReason = "token_count_failed"
			return err
		}
		if int(count) >= maxTokens {
			burnReason = "token_limit_reached"
			return model.ErrAuthFlowBurn
		}
		key, err := common.GenerateKey()
		if err != nil {
			failureReason = "token_key_failed"
			return err
		}
		token = &model.Token{
			UserId:              flow.UserId,
			Name:                payload.TokenName,
			Key:                 key,
			Status:              common.TokenStatusEnabled,
			CreatedTime:         now,
			AccessedTime:        now,
			ExpiredTime:         payload.ExpiredTime,
			RemainQuota:         0,
			UnlimitedQuota:      true,
			ModelLimitsEnabled:  false,
			Group:               payload.TokenGroup,
			CrossGroupRetry:     false,
			AllowUserQuotaQuery: true,
		}
		if err := tx.Create(token).Error; err != nil {
			failureReason = "token_create_failed"
			return err
		}
		payload.IssuedTokenID = token.Id
		updatedPayload, err := common.Marshal(payload)
		if err != nil {
			failureReason = "token_payload_update_failed"
			return err
		}
		if err := tx.Model(&model.AuthFlow{}).Where("id = ?", flow.Id).Update("payload", string(updatedPayload)).Error; err != nil {
			failureReason = "token_payload_update_failed"
			return err
		}
		return nil
	})
	if err != nil {
		switch {
		case errors.Is(err, model.ErrAuthFlowBurn):
			writeOAuth2InvalidGrant(c, auditUserID, auditRole, clientID, burnReason)
		case errors.Is(err, model.ErrAuthFlowConsumed):
			replayedFlow, replayErr := model.GetAuthFlowByTokenAnyState(code, model.AuthFlowPurposeOAuth2Code)
			if replayErr == nil && replayedFlow != nil {
				var replayedPayload oauth2AuthorizationCodePayload
				tokenID := 0
				replayClientID := clientID
				if common.UnmarshalJsonStr(replayedFlow.Payload, &replayedPayload) == nil {
					tokenID = replayedPayload.IssuedTokenID
					if replayedPayload.ClientID != "" {
						replayClientID = replayedPayload.ClientID
					}
					if replayedPayload.IssuedTokenID > 0 {
						if revokeErr := model.RevokeTokenByID(replayedPayload.IssuedTokenID, replayedFlow.UserId); revokeErr != nil {
							common.SysLog(common.LogText("failed to revoke OAuth2 token on code replay"))
						}
					}
				}
				recordOAuth2Audit(c, replayedFlow.UserId, 0, "oauth2.code_replay_detected", map[string]any{
					"client_id": replayClientID,
					"token_id":  tokenID,
				}, false, http.StatusBadRequest)
			}
			writeOAuth2TokenError(c, http.StatusBadRequest, "invalid_grant", invalidGrantDescription)
		case errors.Is(err, model.ErrAuthFlowExpired), errors.Is(err, model.ErrAuthFlowInvalid):
			recordOAuth2Audit(c, 0, 0, "oauth2.token_failed", map[string]any{
				"client_id": clientID,
				"reason":    "invalid_or_expired_code",
			}, false, http.StatusBadRequest)
			writeOAuth2TokenError(c, http.StatusBadRequest, "invalid_grant", invalidGrantDescription)
		default:
			common.SysLog(common.LogText("failed to issue OAuth2 token"))
			if failureReason == "" {
				failureReason = "token_issue_failed"
			}
			recordOAuth2Audit(c, auditUserID, auditRole, "oauth2.token_failed", map[string]any{
				"client_id": clientID,
				"reason":    failureReason,
			}, false, http.StatusInternalServerError)
			writeOAuth2TokenError(c, http.StatusInternalServerError, "server_error", "Failed to issue access token.")
		}
		return
	}
	recordOAuth2Audit(c, auditUserID, auditRole, "oauth2.token_issued", map[string]any{
		"client_id":    payload.ClientID,
		"token_id":     token.Id,
		"scope":        payload.Scope,
		"expired_time": payload.ExpiredTime,
	}, true, http.StatusOK)
	response := gin.H{
		"access_token": "sk-" + token.Key,
		"token_type":   "Bearer",
		"scope":        payload.Scope,
	}
	if payload.ExpiredTime != -1 {
		remaining := payload.ExpiredTime - now
		if remaining < 0 {
			remaining = 0
		}
		response["expires_in"] = remaining
	}
	c.JSON(http.StatusOK, response)
}

func requireOAuth2EnabledUser(c *gin.Context, userID int) (*model.User, bool) {
	user, err := model.GetUserById(userID, false)
	if err != nil || user == nil || user.Status != common.UserStatusEnabled {
		common.ApiErrorStatus(c, http.StatusForbidden, common.NewMessage("User has been banned"))
		return nil, false
	}
	return user, true
}

func hasDuplicateOAuth2QueryParams(r *http.Request) bool {
	values := r.URL.Query()
	for _, key := range []string{"client_id", "redirect_uri", "response_type", "code_challenge", "code_challenge_method", "scope", "state", "nonce"} {
		if len(values[key]) > 1 {
			return true
		}
	}
	return false
}

func validateOAuth2AuthorizeRequest(c *gin.Context, params oauth2AuthorizeRequestParams) (*oauth2ValidatedAuthorizeRequest, bool) {
	settings, clients, issuer, err := loadOAuth2ServerConfig()
	if err != nil {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("OAuth2 authorization server is not configured."))
		return nil, false
	}
	client, ok := findOAuth2Client(clients, params.ClientID)
	if !ok {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Unknown OAuth2 client."))
		return nil, false
	}
	redirectURI, ok := matchOAuth2RedirectURI(client, params.RedirectURI)
	if !ok {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid OAuth2 redirect URI."))
		return nil, false
	}
	if len(params.State) > oauth2MaxStateBytes || hasOAuth2ControlChars(params.State) {
		writeOAuth2AuthorizeRedirectError(c, redirectURI, "invalid_request", "Invalid state parameter.", "", issuer)
		return nil, false
	}
	if params.ResponseType != "code" {
		writeOAuth2AuthorizeRedirectError(c, redirectURI, "unsupported_response_type", "Only the code response type is supported.", params.State, issuer)
		return nil, false
	}
	if params.CodeChallengeMethod != "S256" {
		writeOAuth2AuthorizeRedirectError(c, redirectURI, "invalid_request", "PKCE code_challenge_method must be S256.", params.State, issuer)
		return nil, false
	}
	if !isValidOAuth2CodeChallenge(params.CodeChallenge) {
		writeOAuth2AuthorizeRedirectError(c, redirectURI, "invalid_request", "A valid S256 code_challenge is required.", params.State, issuer)
		return nil, false
	}
	scopeValues := strings.Fields(params.Scope)
	var scopes []string
	if len(scopeValues) == 0 {
		if len(client.Scopes) == 0 {
			writeOAuth2AuthorizeRedirectError(c, redirectURI, "invalid_scope", "One or more requested scopes are not allowed.", params.State, issuer)
			return nil, false
		}
		defaultScope := client.Scopes[0]
		if slices.Contains(client.Scopes, "openid") {
			defaultScope = "openid"
		}
		scopes = []string{defaultScope}
	} else {
		seen := make(map[string]struct{}, len(scopeValues))
		for _, scope := range scopeValues {
			if !slices.Contains(client.Scopes, scope) {
				writeOAuth2AuthorizeRedirectError(c, redirectURI, "invalid_scope", "One or more requested scopes are not allowed.", params.State, issuer)
				return nil, false
			}
			if _, exists := seen[scope]; !exists {
				seen[scope] = struct{}{}
				scopes = append(scopes, scope)
			}
		}
	}
	return &oauth2ValidatedAuthorizeRequest{
		client:              client,
		redirectURI:         redirectURI,
		scopes:              scopes,
		scope:               strings.Join(scopes, " "),
		state:               params.State,
		codeChallenge:       params.CodeChallenge,
		codeChallengeMethod: params.CodeChallengeMethod,
		issuer:              issuer,
		settings:            settings,
	}, true
}

func matchOAuth2RedirectURI(client system_setting.OAuth2ServerClient, rawURI string) (string, bool) {
	if rawURI == "" || strings.Contains(rawURI, "*") {
		return "", false
	}
	parsed, err := url.Parse(rawURI)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" || parsed.Hostname() == "" || parsed.User != nil || parsed.Opaque != "" || parsed.Fragment != "" {
		return "", false
	}
	if port := parsed.Port(); port != "" {
		if !validOAuth2RedirectPort(port) {
			return "", false
		}
	} else if strings.HasSuffix(parsed.Host, ":") {
		return "", false
	}
	for _, registered := range client.RedirectURIs {
		registeredURL, err := url.Parse(registered)
		if err != nil || registeredURL.Scheme == "" || registeredURL.Host == "" || registeredURL.Hostname() == "" {
			continue
		}
		if !strings.EqualFold(parsed.Scheme, registeredURL.Scheme) || !strings.EqualFold(parsed.Hostname(), registeredURL.Hostname()) {
			continue
		}
		if parsed.EscapedPath() != registeredURL.EscapedPath() || parsed.RawQuery != registeredURL.RawQuery {
			continue
		}
		if client.LoopbackAnyPort && strings.EqualFold(registeredURL.Scheme, "http") && isOAuth2LoopbackHost(registeredURL.Hostname()) {
			return rawURI, true
		}
		if parsed.Port() != registeredURL.Port() {
			continue
		}
		return rawURI, true
	}
	return "", false
}

func isOAuth2LoopbackHost(host string) bool {
	host = strings.ToLower(host)
	return host == "127.0.0.1" || host == "localhost" || host == "::1"
}

func validOAuth2RedirectPort(port string) bool {
	if port == "" {
		return false
	}
	value := 0
	for i := range len(port) {
		if port[i] < '0' || port[i] > '9' {
			return false
		}
		value = value*10 + int(port[i]-'0')
		if value > 65535 {
			return false
		}
	}
	return value >= 1
}

func hasOAuth2ControlChars(value string) bool {
	for i := range len(value) {
		if value[i] < 0x20 || value[i] == 0x7f {
			return true
		}
	}
	return false
}

func isValidOAuth2CodeChallenge(challenge string) bool {
	if len(challenge) != 43 {
		return false
	}
	for i := range len(challenge) {
		c := challenge[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_' {
			continue
		}
		return false
	}
	return true
}

func isValidPKCEVerifier(verifier string) bool {
	if len(verifier) < 43 || len(verifier) > 128 {
		return false
	}
	for i := range len(verifier) {
		c := verifier[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '.' || c == '_' || c == '~' {
			continue
		}
		return false
	}
	return true
}

func oauth2FetchSiteAllowed(request *http.Request, matchedOrigin bool) bool {
	values := request.Header.Values("Sec-Fetch-Site")
	if len(values) == 0 {
		return true
	}
	if len(values) > 1 {
		return false
	}
	switch strings.TrimSpace(values[0]) {
	case "same-origin", "none":
		return true
	case "same-site", "cross-site":
		return matchedOrigin
	default:
		return false
	}
}

func oauth2OriginAllowed(request *http.Request, issuer string) (bool, bool) {
	originValues := request.Header.Values("Origin")
	if len(originValues) == 0 {
		return true, false
	}
	if len(originValues) > 1 || strings.Contains(originValues[0], ",") {
		return false, false
	}
	origin, err := common.NormalizeOrigin(originValues[0])
	if err != nil {
		return false, false
	}
	allowed := make(map[string]struct{})
	addAllowed := func(rawURL string) {
		parsed, err := url.Parse(strings.TrimSpace(rawURL))
		if err != nil || parsed.Scheme == "" || parsed.Host == "" {
			return
		}
		normalized, err := common.NormalizeOrigin(parsed.Scheme + "://" + parsed.Host)
		if err != nil {
			return
		}
		allowed[normalized] = struct{}{}
	}
	addAllowed(issuer)
	addAllowed(system_setting.GetServerAddress())
	addAllowed(os.Getenv("FRONTEND_BASE_URL"))
	for _, trusted := range common.SessionCookieTrustedURLs {
		normalized, err := common.NormalizeOrigin(trusted)
		if err != nil {
			continue
		}
		allowed[normalized] = struct{}{}
	}
	_, ok := allowed[origin]
	return ok, ok
}

func writeOAuth2OriginForbidden(c *gin.Context) {
	common.ApiErrorStatus(c, http.StatusForbidden, common.NewMessage("request origin is not allowed"), gin.H{"code": "AUTH_ORIGIN_FORBIDDEN"})
}

func writeOAuth2AuthorizeRedirectError(c *gin.Context, redirectURI, errorCode, description, state, issuer string) {
	redirectURL := buildOAuth2ErrorRedirect(redirectURI, errorCode, description, state, issuer)
	common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Invalid OAuth2 authorization request"), gin.H{
		"data": gin.H{"redirect_url": redirectURL},
	})
}

func buildOAuth2Redirect(redirectURI string, values url.Values) (string, error) {
	parsed, err := url.Parse(redirectURI)
	if err != nil {
		return "", err
	}
	query := parsed.Query()
	for key, vals := range values {
		if len(vals) > 0 {
			query.Set(key, vals[0])
		}
	}
	parsed.RawQuery = query.Encode()
	return parsed.String(), nil
}

func buildOAuth2ErrorRedirect(redirectURI, errorCode, description, state, issuer string) string {
	values := url.Values{}
	values.Set("error", errorCode)
	if description != "" {
		values.Set("error_description", description)
	}
	if state != "" {
		values.Set("state", state)
	}
	values.Set("iss", issuer)
	redirectURL, err := buildOAuth2Redirect(redirectURI, values)
	if err != nil {
		return redirectURI
	}
	return redirectURL
}

func buildOAuth2SuccessRedirect(redirectURI, code, state, issuer string) string {
	values := url.Values{}
	values.Set("code", code)
	if state != "" {
		values.Set("state", state)
	}
	values.Set("iss", issuer)
	redirectURL, err := buildOAuth2Redirect(redirectURI, values)
	if err != nil {
		return redirectURI
	}
	return redirectURL
}

func writeOAuth2TokenError(c *gin.Context, status int, code, description string) {
	c.JSON(status, gin.H{
		"error":             code,
		"error_description": description,
	})
}

func writeOAuth2InvalidGrant(c *gin.Context, userID, role int, clientID, reason string) {
	recordOAuth2Audit(c, userID, role, "oauth2.token_failed", map[string]any{
		"client_id": clientID,
		"reason":    reason,
	}, false, http.StatusBadRequest)
	writeOAuth2TokenError(c, http.StatusBadRequest, "invalid_grant", "The authorization code is invalid, expired, or has already been used.")
}

func recordOAuth2Audit(c *gin.Context, userID, role int, action string, params map[string]any, success bool, status int) {
	if params == nil {
		params = map[string]any{}
	}
	if role == 0 && userID > 0 {
		if user, err := model.GetUserById(userID, false); err == nil && user != nil {
			role = user.Role
		}
	}
	model.RecordOperationAuditLog(userID, role, action, c.ClientIP(), action, params, nil, &model.AuditRequestInfo{
		Method:  c.Request.Method,
		Route:   c.FullPath(),
		Path:    c.FullPath(),
		Status:  status,
		Success: success,
	}, c)
}
