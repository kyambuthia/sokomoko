package routes

import (
	"bytes"
	"strings"
	"testing"
)

func TestPartnerDashboardOverdueNoticeLinksToAllOrders(t *testing.T) {
	templates := bookingMessagesTemplates(t)
	var body bytes.Buffer
	if err := templates.PartnerDashboard.ExecuteTemplate(&body, "main-area", PartnerDashboardData{
		StoreName:     "Demo Store",
		OverdueOrders: 2,
		Role:          "partner",
		Username:      "partner",
	}); err != nil {
		t.Fatalf("execute partner dashboard: %v", err)
	}

	html := body.String()
	if !strings.Contains(html, `href="/orders"`) {
		t.Fatalf("overdue notice missing /orders link:\n%s", html)
	}
	if strings.Contains(html, `href="/orders?status=new"`) {
		t.Fatalf("overdue notice still filters to new orders:\n%s", html)
	}
}
