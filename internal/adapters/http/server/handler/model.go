package handler

import (
	"time"

	"github.com/andrewshostak/result-service/internal/app/models"
	"github.com/gin-gonic/gin"
)

type CreateMatchRequest struct {
	StartsAt  time.Time `binding:"required" json:"starts_at" time_format:"2006-01-02T15:04:05Z07:00"`
	AliasHome string    `binding:"required" json:"alias_home"`
	AliasAway string    `binding:"required" json:"alias_away"`
}

type CreateSubscriptionRequest struct {
	MatchID   uint   `binding:"required" json:"match_id"`
	URL       string `binding:"required" json:"url"`
	SecretKey string `binding:"required" json:"secret_key"`
}

type DeleteSubscriptionQueryRequest struct {
	StartsAt  time.Time `form:"starts_at" binding:"required" time_format:"2006-01-02T15:04:05Z07:00"`
	AliasHome string    `form:"alias_home" binding:"required"`
	AliasAway string    `form:"alias_away" binding:"required"`
	BaseURL   string    `form:"base_url" binding:"required"`
}

type DeleteSubscriptionHeaderRequest struct {
	SecretKey string `header:"X-Secret-Key" binding:"required"`
}

type SearchAliasRequest struct {
	Search string `form:"search" binding:"required"`
}

type TriggerProviderResultCheckRequest struct {
	ProviderMatchID uint `json:"provider_match_id" binding:"required"`
}

type TriggerSubscriptionNotificationRequest struct {
	SubscriptionID uint `json:"subscription_id" binding:"required"`
}

type ErrorResponse struct {
	Code  string `json:"code"`
	Error string `json:"error"`
}

func NewErrorResponse(code models.Code, error error) ErrorResponse {
	return ErrorResponse{
		Code:  string(code),
		Error: error.Error(),
	}
}

func (cmr *CreateMatchRequest) ToDomain() models.CreateMatchRequest {
	return models.CreateMatchRequest{
		StartsAt:  cmr.StartsAt.UTC(),
		AliasHome: cmr.AliasHome,
		AliasAway: cmr.AliasAway,
	}
}

func (csr *CreateSubscriptionRequest) ToDomain() models.CreateSubscriptionRequest {
	return models.CreateSubscriptionRequest{
		MatchID:   csr.MatchID,
		URL:       csr.URL,
		SecretKey: csr.SecretKey,
	}
}

func (dsr *DeleteSubscriptionQueryRequest) ToDomain(secretKey string) models.DeleteSubscriptionRequest {
	return models.DeleteSubscriptionRequest{
		StartsAt:  dsr.StartsAt.UTC(),
		AliasHome: dsr.AliasHome,
		AliasAway: dsr.AliasAway,
		BaseURL:   dsr.BaseURL,
		SecretKey: secretKey,
	}
}

func RespondError(c *gin.Context, status int, code models.Code, err error) {
	_ = c.Error(err)
	c.JSON(status, NewErrorResponse(code, err))
}
