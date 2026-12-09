//go:build detail

package verbs

import (
	"context"
	"errors"
	"fmt"
	"math/rand"
	"os"
	"testing"
	"time"

	"github.com/jambonz-selfhosting/smoke-tester/internal/provision"
	jsip "github.com/jambonz-selfhosting/smoke-tester/internal/sip"
	"github.com/jambonz-selfhosting/smoke-tester/internal/webhook"
)

// TestGatewayInactive_Inbound — an inbound carrier gateway set inactive takes that
// source IP out of service: INVITEs to the carrier's DIDs get 503 and OPTIONS get 503
// whatever the R-URI, unless another carrier still has an active gateway on the IP.
// Needs the SBC started with JAMBONES_ENABLE_INACTIVE_GATEWAY_BLOCKING=true on both inbound
// and sbc-sip-sidecar (a short JAMBONES_INACTIVE_GATEWAY_REFRESH helps); runs only with SMOKE_GATEWAY_INACTIVE=1.
// Not parallel: the gateways are the tester's own IP.
//
// Steps:
//  1. learn-public-ip — OPTIONS to the SBC, read received= off the Via
//  2. provision — app (sip:decline 486), carrier A, inactive /32 gateway, DID
//  3. invite-inactive — INVITE the DID: 503
//  4. options-ip-inactive — OPTIONS sip:<sbc ip>: 503
//  5. options-realm-inactive — OPTIONS sip:<realm>: 503 (R-URI does not matter)
//  6. shared-ip — carrier B with an active gateway on the same IP: OPTIONS 200,
//     INVITE to carrier A's DID still 503
//  7. shared-ip-inactive — B's gateway set inactive: OPTIONS 503 again
//  8. activate — PUT is_active=true on A's gateway
//  9. invite-active — INVITE reaches the app: 486
//  10. options-ip-active — OPTIONS sip:<sbc ip>: 200
func TestGatewayInactive_Inbound(t *testing.T) {
	if os.Getenv("SMOKE_GATEWAY_INACTIVE") != "1" {
		t.Skip("SMOKE_GATEWAY_INACTIVE=1 not set (needs inactive gateway blocking enabled on the SBC)")
	}
	requireWebhook(t)
	if cfg.SBCPublicIP == nil {
		t.Skip("JAMBONZ_SBC_PUBLIC_IP not set")
	}
	ctx := WithTimeout(t, 400*time.Second)
	uas := claimUAS(t, ctx)
	sbcURI := "sip:" + cfg.SBCPublicIP.String()
	realmURI := "sip:" + suite.SIPRealm

	s := Step(t, "learn-public-ip")
	publicIP := os.Getenv("SMOKE_PUBLIC_IP")
	if publicIP == "" {
		res, err := uas.Stack.Options(ctx, sbcURI, "udp")
		if err != nil {
			s.Fatalf("OPTIONS %s: %v", sbcURI, err)
		}
		publicIP = jsip.ReceivedIP(res)
	}
	if publicIP == "" {
		s.Fatalf("no public IP on the OPTIONS response Via; set SMOKE_PUBLIC_IP")
	}
	s.Logf("tester public IP %s", publicIP)
	s.Done()

	netmask, inbound, outbound := 32, true, false
	gateway := func(carrierSID string, active bool) string {
		return client.ManagedSipGateway(t, ctx, provision.SipGatewayCreate{
			VoipCarrierSID: carrierSID,
			IPv4:           publicIP,
			Netmask:        &netmask,
			Inbound:        &inbound,
			Outbound:       &outbound,
			IsActive:       &active,
		})
	}
	carrier := func(name string) string {
		return client.ManagedVoipCarrier(t, ctx, provision.VoipCarrierCreate{
			Name:               provision.Name(name),
			AccountSID:         suite.AccountSID,
			ServiceProviderSID: cfg.SPSID, // inbound only matches gateways of SP-owned carriers
		})
	}
	setActive := func(s *StepCtx, gwSID string, active bool) {
		if err := client.UpdateSipGateway(ctx, gwSID, provision.SipGatewayUpdate{IsActive: &active}); err != nil {
			s.Fatalf("PUT is_active=%v: %v", active, err)
		}
	}
	expectOptions := func(s *StepCtx, dest string, want int, why string) {
		if code, err := waitOptionsStatus(ctx, uas, dest, want, 90*time.Second); code != want {
			s.Fatalf("OPTIONS %s: got %d (%v), want %d (%s)", dest, code, err, want, why)
		}
	}

	s = Step(t, "provision")
	testID, sess := claimSession(t)
	sess.ScriptCallHook(webhook.Script{V("sip:decline", "status", 486, "reason", "Gateway Active")})
	appSID := provisionWebhookApp(t, ctx, "gw-inactive")
	carrierA := carrier("gw-inactive")
	gwA := gateway(carrierA, false)
	did := fmt.Sprintf("1555%07d", rand.Intn(10_000_000)) //nolint:gosec // test DID
	client.ManagedPhoneNumber(t, ctx, provision.PhoneNumberCreate{
		Number:         did,
		VoipCarrierSID: carrierA,
		AccountSID:     suite.AccountSID,
		ApplicationSID: appSID,
	})
	didURI := fmt.Sprintf("sip:%s@%s", did, cfg.SBCPublicIP.String())
	opts := jsip.InviteOptions{
		Transport: "tcp",
		FromUser:  "+15550001111",
		FromHost:  publicIP,
		Headers:   jsip.H{webhook.CorrelationHeader: testID},
	}
	s.Done()

	expectInactiveInvite := func(s *StepCtx) {
		rej := inviteStatus(t, ctx, uas, didURI, opts)
		if rej == nil || rej.StatusCode != 503 {
			s.Fatalf("INVITE from inactive gateway: got %v, want 503", rej)
		}
		if got := rej.RejectedHeader("X-Reason"); got != "Inbound gateway is inactive" {
			s.Fatalf("503 X-Reason=%q, want the inactive-gateway reason", got)
		}
	}

	s = Step(t, "invite-inactive")
	expectInactiveInvite(s)
	s.Done()

	s = Step(t, "options-ip-inactive")
	expectOptions(s, sbcURI, 503, "only carrier on the IP is inactive")
	s.Done()

	s = Step(t, "options-realm-inactive")
	expectOptions(s, realmURI, 503, "the R-URI does not matter")
	s.Done()

	s = Step(t, "shared-ip")
	gwB := gateway(carrier("gw-active"), true)
	expectOptions(s, sbcURI, 200, "another carrier is active on the IP")
	expectInactiveInvite(s)
	s.Done()

	s = Step(t, "shared-ip-inactive")
	setActive(s, gwB, false)
	expectOptions(s, sbcURI, 503, "both carriers on the IP are inactive")
	s.Done()

	s = Step(t, "activate")
	setActive(s, gwA, true)
	s.Done()

	s = Step(t, "invite-active")
	if rej := inviteStatus(t, ctx, uas, didURI, opts); rej == nil || rej.StatusCode != 486 {
		s.Fatalf("INVITE from active gateway: got %v, want 486 from the app", rej)
	}
	s.Done()

	s = Step(t, "options-ip-active")
	expectOptions(s, sbcURI, 200, "carrier A is active again")
	s.Done()
}

// inviteStatus places the INVITE and returns the rejection; an answered call is
// hung up and reported as a nil rejection.
func inviteStatus(t *testing.T, ctx context.Context, uas *UAS, dest string, opts jsip.InviteOptions) *jsip.InviteRejected {
	t.Helper()
	ictx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	call, err := uas.Stack.Invite(ictx, dest, opts)
	if err == nil {
		_ = call.Hangup()
		return nil
	}
	var rej *jsip.InviteRejected
	if errors.As(err, &rej) {
		return rej
	}
	t.Logf("INVITE %s: %v", dest, err)
	return nil
}

// optionsStatus returns the final status, or 0 and the transport error.
func optionsStatus(ctx context.Context, uas *UAS, dest string) (int, error) {
	octx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	res, err := uas.Stack.Options(octx, dest, "tcp")
	if err != nil {
		return 0, err
	}
	return res.StatusCode, nil
}

// waitOptionsStatus polls until dest answers want: the SBC refreshes its view
// of inactive gateways on a timer.
func waitOptionsStatus(ctx context.Context, uas *UAS, dest string, want int, max time.Duration) (int, error) {
	deadline := time.Now().Add(max)
	for {
		code, err := optionsStatus(ctx, uas, dest)
		if code == want || time.Now().After(deadline) {
			return code, err
		}
		select {
		case <-ctx.Done():
			return code, ctx.Err()
		case <-time.After(3 * time.Second):
		}
	}
}
