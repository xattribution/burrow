package broker

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Billing through Stripe's hosted pages. No card details come near this server.
// A webhook only says that something changed: what is true now is read back from
// Stripe, so events may arrive late, twice or out of order.

type Stripe struct {
	Key           string // sk_… or rk_…
	WebhookSecret string // whsec_…
	PriceMonthly  string // price_…
	PriceYearly   string
	Tax           bool   // let Stripe Tax work out sales tax and VAT
	API           string // for tests
}

func (st *Stripe) check() error {
	if st.Key == "" || st.WebhookSecret == "" || st.PriceMonthly == "" {
		return errors.New("Stripe needs a key, a webhook secret and a monthly price")
	}
	if st.API == "" {
		st.API = "https://api.stripe.com"
	}
	return nil
}

type stripeErr struct {
	status int
	Err    struct{ Type, Code, Message string } `json:"error"`
}

func (e *stripeErr) Error() string {
	return fmt.Sprintf("Stripe answered %d %s %s: %s", e.status, e.Err.Type, e.Err.Code, e.Err.Message)
}

func (s *Server) stripe(ctx context.Context, method, path string, form url.Values, idem string, out any) error {
	var body io.Reader
	u := s.cfg.Stripe.API + path
	if method == "GET" {
		if len(form) > 0 {
			u += "?" + form.Encode()
		}
	} else {
		body = strings.NewReader(form.Encode())
	}
	req, err := http.NewRequestWithContext(ctx, method, u, body)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+s.cfg.Stripe.Key)
	if body != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	if idem != "" {
		req.Header.Set("Idempotency-Key", idem)
	}
	res, err := s.cfg.Client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	b, err := io.ReadAll(io.LimitReader(res.Body, 4<<20))
	if err != nil {
		return err
	}
	if res.StatusCode != 200 {
		e := &stripeErr{status: res.StatusCode}
		_ = json.Unmarshal(b, e)
		return e
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(b, out)
}

var (
	errNoBilling = fail(404, "no_billing", "There is nothing to pay on this server.")
	errBilling   = fail(502, "billing_down", "The billing service couldn't be reached. Try again in a minute.")
)

func (s *Server) billingErr(err error) error {
	s.cfg.Logf("billing: %v", err)
	return errBilling
}

func live(status string) bool {
	switch status {
	case "active", "trialing", "past_due", "unpaid", "paused":
		return true
	}
	return false
}

func (s *Server) checkout(ctx context.Context, acctID, interval string) (string, error) {
	st := s.cfg.Stripe
	if st == nil {
		return "", errNoBilling
	}
	price := st.PriceMonthly
	switch interval {
	case "", "month":
		interval = "month"
	case "year":
		price = st.PriceYearly
	default:
		return "", errBad
	}
	if price == "" {
		return "", fail(400, "no_price", "There is no yearly plan.")
	}
	mu := s.lock(acctID) // two clicks get the same checkout
	mu.Lock()
	defer mu.Unlock()
	a, err := s.st.account(acctID)
	if err != nil {
		return "", err
	}
	if a == nil {
		return "", errNotFound
	}
	if live(a.SubStatus) {
		return "", fail(409, "has_plan", "This account already has a plan. Change it under Manage billing.")
	}
	now := s.unix()
	if a.CheckoutURL != "" && a.CheckoutKind == interval && a.CheckoutUntil > now+60 {
		return a.CheckoutURL, nil
	}
	if a.Customer == "" {
		var c struct{ ID string }
		f := url.Values{"metadata[burrow_account]": {a.ID}}
		if a.Email != "" {
			f.Set("email", a.Email)
		}
		if err := s.stripe(ctx, "POST", "/v1/customers", f, "customer-"+a.ID, &c); err != nil {
			return "", s.billingErr(err)
		}
		a.Customer = c.ID
		if _, err := s.st.exec(`UPDATE accounts SET customer=? WHERE id=?`, c.ID, a.ID); err != nil {
			return "", err
		}
	}
	if a.CheckoutID != "" { // switching between monthly and yearly must not leave two open
		_ = s.stripe(ctx, "POST", "/v1/checkout/sessions/"+url.PathEscape(a.CheckoutID)+"/expire", nil, "", nil)
	}
	until := now + 31*60 // Stripe's shortest is 30 minutes
	f := url.Values{
		"mode": {"subscription"}, "customer": {a.Customer}, "client_reference_id": {a.ID},
		"line_items[0][price]": {price}, "line_items[0][quantity]": {"1"},
		"subscription_data[metadata][burrow_account]": {a.ID},
		"success_url": {s.cfg.URL + "/account?paid=1"}, "cancel_url": {s.cfg.URL + "/account"},
		"expires_at": {strconv.FormatInt(until, 10)},
	}
	if a.TrialEnd > now+49*3600 { // paying early doesn't cost the rest of the free month. Stripe wants 48 hours
		f.Set("subscription_data[trial_end]", strconv.FormatInt(a.TrialEnd, 10))
	}
	if st.Tax {
		f.Set("automatic_tax[enabled]", "true")
		f.Set("customer_update[address]", "auto")
	}
	var c struct{ ID, URL string }
	if err := s.stripe(ctx, "POST", "/v1/checkout/sessions", f, "", &c); err != nil {
		return "", s.billingErr(err)
	}
	if _, err := s.st.exec(`UPDATE accounts SET checkout_url=?, checkout_kind=?, checkout_id=?, checkout_until=? WHERE id=?`, c.URL, interval, c.ID, until, a.ID); err != nil {
		return "", err
	}
	return c.URL, nil
}

func (s *Server) portal(ctx context.Context, acctID string) (string, error) {
	if s.cfg.Stripe == nil {
		return "", errNoBilling
	}
	a, err := s.st.account(acctID)
	if err != nil {
		return "", err
	}
	if a == nil || a.Customer == "" {
		return "", fail(409, "no_plan", "This account has no billing yet.")
	}
	var p struct{ URL string }
	if err := s.stripe(ctx, "POST", "/v1/billing_portal/sessions", url.Values{"customer": {a.Customer}, "return_url": {s.cfg.URL + "/account"}}, "", &p); err != nil {
		return "", s.billingErr(err)
	}
	return p.URL, nil
}

func (s *Server) deviceCheckout(c *call) error {
	var in struct {
		Interval string `json:"interval"`
	}
	if len(c.body) > 0 && c.read(&in) != nil {
		return errBad
	}
	u, err := s.checkout(c.r.Context(), c.dev.Account, in.Interval)
	if err != nil {
		return err
	}
	return c.json(map[string]string{"url": u})
}

func (s *Server) devicePortal(c *call) error {
	u, err := s.portal(c.r.Context(), c.dev.Account)
	if err != nil {
		return err
	}
	return c.json(map[string]string{"url": u})
}

const webhookSkew = 5 * time.Minute

func (s *Server) checkWebhook(header string, body []byte) bool {
	var ts string
	var sigs []string
	for _, f := range strings.Split(header, ",") {
		k, v, _ := strings.Cut(strings.TrimSpace(f), "=")
		switch k {
		case "t":
			ts = v
		case "v1":
			sigs = append(sigs, v)
		}
	}
	t, err := strconv.ParseInt(ts, 10, 64)
	if err != nil {
		return false
	}
	if d := s.now().Sub(time.Unix(t, 0)); d > webhookSkew || d < -webhookSkew {
		return false
	}
	h := hmac.New(sha256.New, []byte(s.cfg.Stripe.WebhookSecret))
	h.Write([]byte(ts + "."))
	h.Write(body)
	want := h.Sum(nil)
	for _, v := range sigs {
		if got, err := hex.DecodeString(v); err == nil && hmac.Equal(got, want) {
			return true
		}
	}
	return false
}

func (s *Server) stripeWebhook(w http.ResponseWriter, r *http.Request) error {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		return errBad
	}
	if !s.checkWebhook(r.Header.Get("Stripe-Signature"), body) {
		return fail(400, "bad_signature", "The webhook's signature is wrong.")
	}
	var ev struct {
		ID, Type string
		Data     struct {
			Object struct {
				ID           string          `json:"id"`
				Subscription json.RawMessage `json:"subscription"`
			} `json:"object"`
		} `json:"data"`
	}
	if parse(body, &ev) != nil || ev.ID == "" {
		return errBad
	}
	sub := ""
	switch {
	case ev.Type == "checkout.session.completed":
		_ = json.Unmarshal(ev.Data.Object.Subscription, &sub)
	case strings.HasPrefix(ev.Type, "customer.subscription."):
		sub = ev.Data.Object.ID
	}
	s.stripeMu.Lock()
	defer s.stripeMu.Unlock()
	var n int
	if err := s.st.db.QueryRow(`SELECT count(*) FROM stripe_events WHERE id=?`, ev.ID).Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		if sub != "" {
			// an error here answers 5xx, and Stripe sends the event again
			if err := s.syncSubscription(r.Context(), sub); err != nil {
				return s.billingErr(err)
			}
		}
		if _, err := s.st.exec(`INSERT OR IGNORE INTO stripe_events(id,ts) VALUES(?,?)`, ev.ID, s.unix()); err != nil {
			return err
		}
	}
	writeJSON(w, 200, map[string]bool{"received": true})
	return nil
}

type subscription struct {
	ID       string
	Status   string
	Customer string
	Metadata map[string]string
	End      int64 `json:"current_period_end"`
	Items    struct {
		Data []struct {
			End int64 `json:"current_period_end"` // where newer API versions have it
		}
	}
}

// syncSubscription copies a subscription's state from Stripe onto its account.
func (s *Server) syncSubscription(ctx context.Context, id string) error {
	var sub subscription
	err := s.stripe(ctx, "GET", "/v1/subscriptions/"+url.PathEscape(id), nil, "", &sub)
	var se *stripeErr
	if errors.As(err, &se) && se.status == 404 {
		_, err := s.st.exec(`UPDATE accounts SET sub_status='canceled', past_due_since=0 WHERE subscription=?`, id)
		return err
	}
	if err != nil {
		return err
	}
	for _, i := range sub.Items.Data {
		sub.End = max(sub.End, i.End)
	}
	a, err := s.st.acctWhere(`customer=? AND customer<>''`, sub.Customer)
	if err != nil {
		return err
	}
	if a == nil {
		if acctID := sub.Metadata["burrow_account"]; acctID != "" && live(sub.Status) {
			s.cfg.Logf("billing: subscription %s is for account %s, which isn't here. If the account was deleted, cancel the subscription in Stripe", sub.ID, acctID)
		}
		return nil // Stripe may hold other business of the same owner
	}
	if a.Subscription != "" && a.Subscription != sub.ID && live(a.SubStatus) {
		if live(sub.Status) {
			s.cfg.Logf("billing: account %s has two subscriptions, %s and %s. Refund and cancel one in Stripe", a.ID, a.Subscription, sub.ID)
		}
		return nil
	}
	due := int64(0)
	if sub.Status == "past_due" || sub.Status == "unpaid" {
		if due = a.PastDueSince; due == 0 {
			due = s.unix()
		}
	}
	before := s.plan(a).State
	if _, err := s.st.exec(`UPDATE accounts SET subscription=?, sub_status=?, period_end=?, past_due_since=?, checkout_url='', checkout_id='', checkout_until=0 WHERE id=?`,
		sub.ID, sub.Status, sub.End, due, a.ID); err != nil {
		return err
	}
	if a, err = s.st.account(a.ID); err == nil && a != nil {
		if after := s.plan(a).State; after != before {
			s.planChanged(a.ID, after)
		}
	}
	return err
}

// refreshSubscriptions asks Stripe about subscriptions whose period ended without
// word of a renewal, in case webhooks got lost.
func (s *Server) refreshSubscriptions() {
	if s.cfg.Stripe == nil {
		return
	}
	rows, err := s.st.db.Query(`SELECT subscription FROM accounts WHERE sub_status IN ('active','trialing','past_due','unpaid') AND period_end<? ORDER BY period_end LIMIT 200`, s.unix()-6*3600)
	if err != nil {
		return
	}
	var ids []string
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()
	if len(ids) == 0 {
		return
	}
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		for _, id := range ids {
			if s.ctx.Err() != nil {
				return
			}
			s.stripeMu.Lock()
			err := s.syncSubscription(s.ctx, id)
			s.stripeMu.Unlock()
			if err != nil {
				s.cfg.Logf("billing: %v", err)
				return
			}
		}
	}()
}

// endBilling cancels everything a customer pays for, before the account goes.
func (s *Server) endBilling(ctx context.Context, a *acct) error {
	if s.cfg.Stripe == nil || a.Customer == "" {
		return nil
	}
	if a.CheckoutID != "" { // fails if it was already paid, which the list below then shows
		_ = s.stripe(ctx, "POST", "/v1/checkout/sessions/"+url.PathEscape(a.CheckoutID)+"/expire", nil, "", nil)
	}
	var list struct{ Data []subscription }
	if err := s.stripe(ctx, "GET", "/v1/subscriptions", url.Values{"customer": {a.Customer}, "limit": {"100"}}, "", &list); err != nil {
		return err
	}
	for _, sub := range list.Data { // the list leaves out canceled ones
		if err := s.stripe(ctx, "DELETE", "/v1/subscriptions/"+url.PathEscape(sub.ID), nil, "", nil); err != nil {
			return err
		}
	}
	return nil
}
