package broker

import "time"

// Plans. A server without Stripe has none: every account is "self_hosted". When a
// plan ends, only what the server carries stops: tunnels, the relay and share
// hostnames. The device list, presence and events go on, so devices keep finding
// each other on a home network.

func (s *Server) plan(a *acct) planInfo {
	if s.cfg.Stripe == nil {
		return planInfo{State: "self_hosted"}
	}
	now := s.unix()
	switch a.SubStatus {
	case "active", "trialing": // trialing: subscribed before the free month was over
		return planInfo{"active", a.PeriodEnd}
	}
	if now < a.TrialEnd {
		return planInfo{"trial", a.TrialEnd}
	}
	if a.PastDueSince > 0 {
		until := a.PastDueSince + int64(s.cfg.Grace/time.Second)
		if now < until {
			return planInfo{"past_due", until}
		}
		return planInfo{"ended", until}
	}
	return planInfo{"ended", max(a.TrialEnd, a.PeriodEnd)}
}

// planOpen says whether the server carries traffic for an account.
func (s *Server) planOpen(id string) (bool, error) {
	if s.cfg.Stripe == nil {
		return true, nil
	}
	a, err := s.st.account(id)
	if err != nil || a == nil {
		return false, err
	}
	return s.plan(a).State != "ended", nil
}

// planChanged tells the devices, and cuts the tunnels of an account whose plan ended.
func (s *Server) planChanged(id, state string) {
	if state == "ended" {
		for _, t := range s.tunnels.all() {
			if t.account == id {
				s.tunnels.remove(t)
				t.close()
			}
		}
	}
	s.hub.fire(id, "plan")
}

// checkPlans notices plans that ran out by the clock, for accounts that are connected.
func (s *Server) checkPlans() {
	if s.cfg.Stripe == nil {
		return
	}
	ids := map[string]bool{}
	for _, id := range s.hub.accounts() {
		ids[id] = true
	}
	for _, t := range s.tunnels.all() {
		ids[t.account] = true
	}
	now := map[string]string{}
	for id := range ids {
		if a, err := s.st.account(id); err == nil && a != nil {
			now[id] = s.plan(a).State
			// a tunnel may have opened just before the end, so "ended" is checked every time
			if was, ok := s.plans[id]; (ok && was != now[id]) || (now[id] == "ended" && s.hasTunnel(id)) {
				s.planChanged(id, now[id])
			}
		}
	}
	s.plans = now
}

func (s *Server) hasTunnel(acct string) bool {
	for _, t := range s.tunnels.all() {
		if t.account == acct {
			return true
		}
	}
	return false
}
