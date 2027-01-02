package controller

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/gin-gonic/gin"
)

func TestCapOptionsHideCredential(t *testing.T) {
	old := common.OptionMap
	t.Cleanup(func() { common.OptionMap = old })
	common.OptionMap = map[string]string{
		"BotProtectionProvider": "cap",
		"CapConfigSecret":       `{"endpoint":"https://cap.example.com/site","secret":"private-cap-secret"}`,
	}
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest("GET", "/api/option/", nil)
	GetOptions(c)
	body := w.Body.String()
	if strings.Contains(body, "private-cap-secret") || strings.Contains(body, "CapConfigSecret") ||
		!strings.Contains(body, "https://cap.example.com/site/") {
		t.Fatal("expected only the public Cap endpoint")
	}
}
