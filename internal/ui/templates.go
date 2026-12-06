package ui

import (
	"html/template"
)

type Templates struct {
	Services             *template.Template
	ServiceDetail        *template.Template
	PartnerServices      *template.Template
	PartnerServiceEdit   *template.Template
	PartnerBookings      *template.Template
	Index                *template.Template
	Search               *template.Template
	Store                *template.Template
	Product              *template.Template
	Cart                 *template.Template
	Checkout             *template.Template
	Payment              *template.Template
	Account              *template.Template
	AccountOrderDetail   *template.Template
	AccountBookings      *template.Template
	EmailConfirm         *template.Template
	Messages             *template.Template
	MessageReports       *template.Template
	AdminDashboard       *template.Template
	AdminProducts        *template.Template
	AdminOrders          *template.Template
	AdminOrderDetail     *template.Template
	AdminReports         *template.Template
	AdminDeliveries      *template.Template
	AdminCategories      *template.Template
	AdminDiscounts       *template.Template
	AdminPartners        *template.Template
	AdminPayments        *template.Template
	AdminTeam            *template.Template
	AdminAudit           *template.Template
	AdminLogin           *template.Template
	AdminSetup           *template.Template
	StaffSignup          *template.Template
	PartnerSetup         *template.Template
	PartnerDashboard     *template.Template
	PartnerProducts      *template.Template
	PartnerProductNew    *template.Template
	PartnerOrders        *template.Template
	CourierSignup        *template.Template
	CourierDashboard     *template.Template
	Login                *template.Template
	Signup               *template.Template
	PasswordResetRequest *template.Template
	PasswordResetConfirm *template.Template
	PasswordChange       *template.Template
}

func ParseTemplates() (*Templates, error) {
	return ParseTemplatesWithDemo(false)
}

// ParseTemplatesWithDemo parses the UI templates with a configurable demo-site banner.
func ParseTemplatesWithDemo(demoMode bool) (*Templates, error) {
	funcMap := templateFuncs(demoMode)

	baseTemplateFiles := []string{
		"templates/base/base.tmpl.html",
		"templates/base/header.tmpl.html",
		"templates/base/nav.tmpl.html",
		"templates/base/footer.tmpl.html",
		"templates/base/partials.tmpl.html",
	}

	base, err := template.New("base").Funcs(funcMap).ParseFS(TmplData, baseTemplateFiles...)
	if err != nil {
		return nil, err
	}

	var tmpls Templates
	pages := []struct {
		target **template.Template
		path   string
	}{
		{&tmpls.Services, "templates/pages/services.html"},
		{&tmpls.ServiceDetail, "templates/pages/service_detail.html"},
		{&tmpls.PartnerServices, "templates/pages/partner_services.html"},
		{&tmpls.PartnerServiceEdit, "templates/pages/partner_service_edit.html"},
		{&tmpls.PartnerBookings, "templates/pages/partner_bookings.html"},
		{&tmpls.Index, "templates/pages/index.html"},
		{&tmpls.Search, "templates/pages/search.html"},
		{&tmpls.Store, "templates/pages/store.html"},
		{&tmpls.Product, "templates/pages/product.html"},
		{&tmpls.Cart, "templates/pages/cart.html"},
		{&tmpls.Checkout, "templates/pages/checkout.html"},
		{&tmpls.Payment, "templates/pages/payment.html"},
		{&tmpls.Account, "templates/pages/account.html"},
		{&tmpls.AccountOrderDetail, "templates/pages/account_order_detail.html"},
		{&tmpls.AccountBookings, "templates/pages/account_service_bookings.html"},
		{&tmpls.EmailConfirm, "templates/pages/email_confirm.html"},
		{&tmpls.Messages, "templates/pages/messages.html"},
		{&tmpls.MessageReports, "templates/pages/message_reports.html"},
		{&tmpls.AdminDashboard, "templates/pages/admin_dashboard.html"},
		{&tmpls.AdminProducts, "templates/pages/admin_products.html"},
		{&tmpls.AdminOrders, "templates/pages/admin_orders.html"},
		{&tmpls.AdminOrderDetail, "templates/pages/admin_order_detail.html"},
		{&tmpls.AdminReports, "templates/pages/admin_reports.html"},
		{&tmpls.AdminDeliveries, "templates/pages/admin_deliveries.html"},
		{&tmpls.AdminCategories, "templates/pages/admin_categories.html"},
		{&tmpls.AdminDiscounts, "templates/pages/admin_discounts.html"},
		{&tmpls.AdminPartners, "templates/pages/admin_partners.html"},
		{&tmpls.AdminPayments, "templates/pages/admin_payments.html"},
		{&tmpls.AdminTeam, "templates/pages/admin_team.html"},
		{&tmpls.AdminAudit, "templates/pages/admin_audit.html"},
		{&tmpls.AdminLogin, "templates/pages/admin_login.html"},
		{&tmpls.AdminSetup, "templates/pages/admin_setup.html"},
		{&tmpls.StaffSignup, "templates/pages/staff_signup.html"},
		{&tmpls.PartnerSetup, "templates/pages/partner_setup.html"},
		{&tmpls.PartnerDashboard, "templates/pages/partner_dashboard.html"},
		{&tmpls.PartnerProducts, "templates/pages/partner_products.html"},
		{&tmpls.PartnerProductNew, "templates/pages/partner_product_new.html"},
		{&tmpls.PartnerOrders, "templates/pages/partner_orders.html"},
		{&tmpls.CourierSignup, "templates/pages/courier_signup.html"},
		{&tmpls.CourierDashboard, "templates/pages/courier_dashboard.html"},
		{&tmpls.Login, "templates/pages/login.html"},
		{&tmpls.Signup, "templates/pages/signup.html"},
		{&tmpls.PasswordResetRequest, "templates/pages/password_reset_request.html"},
		{&tmpls.PasswordResetConfirm, "templates/pages/password_reset_confirm.html"},
		{&tmpls.PasswordChange, "templates/pages/password_change.html"},
	}

	for _, page := range pages {
		cloned, err := base.Clone()
		if err != nil {
			return nil, err
		}
		parsed, err := cloned.ParseFS(TmplData, page.path)
		if err != nil {
			return nil, err
		}
		*page.target = parsed
	}

	return &tmpls, nil
}
