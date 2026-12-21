package controller

import (
	"errors"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

type adminEnsureUserRequest struct {
	IdentityProvider string `json:"identity_provider" binding:"required"`
	IdentityID       string `json:"identity_id" binding:"required"`
	Username         string `json:"username"`
	DisplayName      string `json:"display_name"`
	Email            string `json:"email"`
}

var adminIdentityColumns = map[string]string{
	"oidc":     "oidc_id",
	"github":   "github_id",
	"discord":  "discord_id",
	"wechat":   "wechat_id",
	"telegram": "telegram_id",
	"linuxdo":  "linux_do_id",
}

// EnsureAdminUser finds a new-api user by an external identity or creates an
// enabled common user linked to it. The identity provider is one of the
// provider columns built into new-api (currently oidc, github, discord,
// wechat, telegram, linuxdo).
func EnsureAdminUser(c *gin.Context) {
	var request adminEnsureUserRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		common.ApiError(c, err)
		return
	}
	provider := strings.ToLower(strings.TrimSpace(request.IdentityProvider))
	column, ok := adminIdentityColumns[provider]
	if !ok {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	identityID := strings.TrimSpace(request.IdentityID)
	if identityID == "" {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}

	existing, err := findAdminIdentityUser(column, identityID)
	if err == nil {
		if existing.DeletedAt.Valid {
			common.ApiErrorT(c, "External identity is linked to a deleted user")
			return
		}
		common.ApiSuccess(c, adminUserResponse(existing, provider, identityID, false))
		return
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		common.ApiError(c, err)
		return
	}

	user := model.User{
		Username:    strings.TrimSpace(request.Username),
		DisplayName: strings.TrimSpace(request.DisplayName),
		Email:       strings.TrimSpace(request.Email),
		Role:        common.RoleCommonUser,
		Status:      common.UserStatusEnabled,
	}
	if utf8.RuneCountInString(user.Email) > 50 {
		common.ApiErrorT(c, "Invalid input {{error}}", map[string]any{"error": "email is too long"})
		return
	}
	usernameTaken := true
	if user.Username != "" && utf8.RuneCountInString(user.Username) <= model.UserNameMaxLength {
		exists, err := model.CheckUserExistOrDeleted(user.Username, "")
		if err != nil {
			common.ApiError(c, err)
			return
		}
		usernameTaken = exists
	}
	generatedUsername := usernameTaken
	if generatedUsername {
		user.Username, err = fallbackExternalUsername(provider)
		if err != nil {
			common.ApiError(c, err)
			return
		}
	}
	autoDisplayName := user.DisplayName == ""
	if autoDisplayName {
		user.DisplayName = user.Username
	}
	if utf8.RuneCountInString(user.DisplayName) > 20 {
		user.DisplayName = string([]rune(user.DisplayName)[:20])
	}

	for attempt := 0; ; attempt++ {
		err = model.DB.Transaction(func(tx *gorm.DB) error {
			if err := user.InsertWithTx(tx, 0); err != nil {
				return err
			}
			if err := tx.Model(&user).Update(column, identityID).Error; err != nil {
				return err
			}
			return model.ClaimExternalIdentityWithTx(tx, provider, identityID, user.Id)
		})
		if err == nil {
			break
		}
		if errors.Is(err, model.ErrExternalIdentityAlreadyClaimed) {
			existing, lookupErr := findAdminIdentityUser(column, identityID)
			if lookupErr == nil {
				if existing.DeletedAt.Valid {
					common.ApiErrorT(c, "External identity is linked to a deleted user")
					return
				}
				common.ApiSuccess(c, adminUserResponse(existing, provider, identityID, false))
				return
			}
			if !errors.Is(lookupErr, gorm.ErrRecordNotFound) {
				common.ApiError(c, lookupErr)
				return
			}
			common.ApiError(c, err)
			return
		}
		if generatedUsername && attempt < 4 {
			taken, checkErr := model.CheckUserExistOrDeleted(user.Username, "")
			if checkErr == nil && taken {
				nextUsername, fallbackErr := fallbackExternalUsername(provider)
				if fallbackErr != nil {
					common.ApiError(c, fallbackErr)
					return
				}
				user.Id = 0
				user.Username = nextUsername
				if autoDisplayName {
					user.DisplayName = nextUsername
				}
				continue
			}
		}
		common.ApiError(c, err)
		return
	}
	user.FinalizeOAuthUserCreation(0)
	common.ApiSuccess(c, adminUserResponse(&user, provider, identityID, true))
}

func findAdminIdentityUser(column, identityID string) (*model.User, error) {
	var user model.User
	if err := model.DB.Unscoped().Where(column+" = ?", identityID).First(&user).Error; err != nil {
		return nil, err
	}
	return &user, nil
}

func fallbackExternalUsername(provider string) (string, error) {
	for i := 0; ; i++ {
		candidate := provider + "_" + strconv.Itoa(model.GetMaxUserId()+1+i)
		if len(candidate) > model.UserNameMaxLength {
			continue
		}
		exists, err := model.CheckUserExistOrDeleted(candidate, "")
		if err != nil {
			return "", err
		}
		if !exists {
			return candidate, nil
		}
	}
}

func adminUserResponse(user *model.User, provider, identityID string, created bool) gin.H {
	return gin.H{
		"user_id":           user.Id,
		"username":          user.Username,
		"display_name":      user.DisplayName,
		"identity_provider": provider,
		"identity_id":       identityID,
		"created":           created,
	}
}
