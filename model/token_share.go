package model

import (
	"strings"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// TokenShare designates a read-only consumer for an API token. The consumer
// can view and copy the key and inspect its status, quota and expiry, but
// cannot manage it. Ownership, quota deduction and billing stay unchanged.
// Phase 1 allows at most one consumer per token, enforced by the unique
// index on token_id.
type TokenShare struct {
	Id          int   `json:"id"`
	TokenId     int   `json:"token_id" gorm:"uniqueIndex"`
	UserId      int   `json:"user_id" gorm:"index"`
	CreatedTime int64 `json:"created_time" gorm:"bigint"`
}

// TokenShareUser carries the consumer's public identity for owner-facing
// token responses.
type TokenShareUser struct {
	Id          int    `json:"id"`
	Username    string `json:"username"`
	DisplayName string `json:"display_name"`
}

func GetTokenShare(tokenId int) (*TokenShare, error) {
	share := TokenShare{}
	if err := DB.Where("token_id = ?", tokenId).First(&share).Error; err != nil {
		return nil, err
	}
	return &share, nil
}

// GetTokenShareUsersByTokenIds returns the consumer identity of every shared
// token in the given ids, keyed by token id.
func GetTokenShareUsersByTokenIds(tokenIds []int) (map[int]*TokenShareUser, error) {
	users := make(map[int]*TokenShareUser, len(tokenIds))
	if len(tokenIds) == 0 {
		return users, nil
	}
	var rows []struct {
		TokenId     int
		Id          int
		Username    string
		DisplayName string
	}
	err := DB.Model(&TokenShare{}).
		Select("token_shares.token_id, users.id, users.username, users.display_name").
		Joins("JOIN users ON users.id = token_shares.user_id").
		Where("token_shares.token_id IN (?)", tokenIds).
		Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		users[row.TokenId] = &TokenShareUser{
			Id:          row.Id,
			Username:    row.Username,
			DisplayName: row.DisplayName,
		}
	}
	return users, nil
}

// GetSharedTokens returns the tokens shared with the given user, newest first.
func GetSharedTokens(userId int, startIdx int, num int) ([]*Token, error) {
	var tokens []*Token
	err := DB.Model(&Token{}).
		Joins("JOIN token_shares ON token_shares.token_id = tokens.id").
		Where("token_shares.user_id = ?", userId).
		Order("tokens.id desc").
		Limit(num).Offset(startIdx).
		Find(&tokens).Error
	return tokens, err
}

func CountSharedTokens(userId int) (int64, error) {
	var total int64
	err := DB.Model(&Token{}).
		Joins("JOIN token_shares ON token_shares.token_id = tokens.id").
		Where("token_shares.user_id = ?", userId).
		Count(&total).Error
	return total, err
}

// GetSharedToken returns the token only when it is shared with the given user.
func GetSharedToken(tokenId int, userId int) (*Token, error) {
	if tokenId == 0 || userId == 0 {
		return nil, common.NewMessage("Token ID or user ID is empty")
	}
	token := Token{}
	err := DB.Model(&Token{}).
		Joins("JOIN token_shares ON token_shares.token_id = tokens.id").
		Where("tokens.id = ? AND token_shares.user_id = ?", tokenId, userId).
		First(&token).Error
	if err != nil {
		return nil, err
	}
	return &token, nil
}

// SetTokenShare assigns or replaces the read-only consumer of a token.
// consumerId 0 clears the share.
func SetTokenShare(tokenId int, consumerId int) error {
	return setTokenShare(DB, tokenId, consumerId)
}

func setTokenShare(db *gorm.DB, tokenId int, consumerId int) error {
	if consumerId == 0 {
		return db.Where("token_id = ?", tokenId).Delete(&TokenShare{}).Error
	}
	share := TokenShare{
		TokenId:     tokenId,
		UserId:      consumerId,
		CreatedTime: common.GetTimestamp(),
	}
	return db.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "token_id"}},
		DoUpdates: clause.AssignmentColumns([]string{"user_id"}),
	}).Create(&share).Error
}

func DeleteTokenShares(tokenIds []int) error {
	if len(tokenIds) == 0 {
		return nil
	}
	return DB.Where("token_id IN (?)", tokenIds).Delete(&TokenShare{}).Error
}

// GetSharedTokenOwnerIds returns owner user ids for tokens shared with the
// given user, keyed by token id. Used to annotate the shared list response.
func GetSharedTokenOwnerNames(tokens []*Token) map[int]string {
	names := make(map[int]string, len(tokens))
	ownerIds := make([]int, 0, len(tokens))
	for _, t := range tokens {
		ownerIds = append(ownerIds, t.UserId)
	}
	var rows []struct {
		Id       int
		Username string
	}
	if err := DB.Model(&User{}).Select("id", "username").Where("id IN (?)", ownerIds).Scan(&rows).Error; err != nil {
		return names
	}
	byId := make(map[int]string, len(rows))
	for _, row := range rows {
		byId[row.Id] = row.Username
	}
	for _, t := range tokens {
		names[t.Id] = byId[t.UserId]
	}
	return names
}

const shareableUserSearchLimit = 20

// SearchShareableUsers finds enabled users whose username or display name
// contains the keyword, for picking a token consumer. It returns only public
// identity fields and caps the result count.
func SearchShareableUsers(keyword string) ([]*TokenShareUser, error) {
	users := make([]*TokenShareUser, 0)
	escaped := strings.ReplaceAll(keyword, "!", "!!")
	escaped = strings.ReplaceAll(escaped, "_", "!_")
	escaped = strings.ReplaceAll(escaped, "%", "!%")
	pattern := "%" + escaped + "%"
	err := DB.Model(&User{}).
		Select("id", "username", "display_name").
		Where("status = ?", common.UserStatusEnabled).
		Where("username LIKE ? ESCAPE '!' OR display_name LIKE ? ESCAPE '!'", pattern, pattern).
		Order("id asc").
		Limit(shareableUserSearchLimit).
		Scan(&users).Error
	return users, err
}

// GetShareableUserById resolves a user id to an enabled share target.
func GetShareableUserById(userId int) (*TokenShareUser, error) {
	user := &TokenShareUser{}
	err := DB.Model(&User{}).
		Select("id", "username", "display_name").
		Where("id = ? AND status = ?", userId, common.UserStatusEnabled).
		First(user).Error
	if err != nil {
		return nil, err
	}
	return user, nil
}
