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
// source IP out of service: INVITEs get 503, OPTIONS to the account's sip realm get
// 503, OPTIONS to the SBC IP stay 200. Setting it active again restores both.
// Needs the SBC started with JAMBONES_INBOUND_GATEWAY_INACTIVE=enforce and
// JAMBONES_OPTIONS_GATEWAY_INACTIVE=enforce (short _REFRESH helps); runs only
// with SMOKE_GATEWAY_INACTIVE=1. Not parallel: the gateway is the tester's own IP.
//
// Steps:
//  1. learn-public-ip — OPTIONS to the SBC, read received= off the Via
//  2. provision — app (sip:decline 486), carrier, inactive /32 gateway, DID
//  3. invite-inactive — INVITE the DID: 503
//  4. options-realm-inactive — OPTIONS sip:<realm>: 503
//  5. options-ip — OPTIONS sip:<sbc ip>: 200
//  6. activate — PUT is_active=true
//  7. invite-active — INVITE reaches the app: 486
//  8. options-realm-active — OPTIONS sip:<realm>: 200
func TestGatewayInactive_Inbound(t *testing.T) {
	if os.Getenv("SMOKE_GATEWAY_INACTIVE") != "1" {
		t.Skip("SMOKE_GATEWAY_INACTIVE=1 not set (needs the SBC in enforce mode)")
	}
	requireWebhook(t)
	if cfg.SBCPublicIP == nil {
		t.Skip("JAMBONZ_SBC_PUBLIC_IP not set")
	}
	ctx := WithTimeout(t, 300*time.Second)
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

	s = Step(t, "provision")
	testID, sess := claimSession(t)
	sess.ScriptCallHook(webhook.Script{V("sip:decline", "status", 486, "reason", "Gateway Active")})
	appSID := provisionWebhookApp(t, ctx, "gw-inactive")
	carrierSID := client.ManagedVoipCarrier(t, ctx, provision.VoipCarrierCreate{
		Name:               provision.Name("gw-inactive"),
		AccountSID:         suite.AccountSID,
		ServiceProviderSID: cfg.SPSID, // inbound only matches gateways of SP-owned carriers
	})
	netmask, inbound, outbound, inactive := 32, true, false, false
	gwSID := client.ManagedSipGateway(t, ctx, provision.SipGatewayCreate{
		VoipCarrierSID: carrierSID,
		IPv4:           publicIP,
		Netmask:        &netmask,
		Inbound:        &inbound,
		Outbound:       &outbound,
		IsActive:       &inactive,
	})
	did := fmt.Sprintf("1555%07d", rand.Intn(10_000_000)) //nolint:gosec // test DID
	client.ManagedPhoneNumber(t, ctx, provision.PhoneNumberCreate{
		Number:         did,
		VoipCarrierSID: carrierSID,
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

	s = Step(t, "invite-inactive")
	rej := inviteStatus(t, ctx, uas, didURI, opts)
	if rej == nil || rej.StatusCode != 503 {
		s.Fatalf("INVITE from inactive gateway: got %v, want 503", rej)
	}
	if got := rej.RejectedHeader("X-Reason"); got != "Inbound gateway is inactive" {
		s.Fatalf("503 X-Reason=%q, want the inactive-gateway reason", got)
	}
	s.Done()

	s = Step(t, "options-realm-inactive")
	if code, err := waitOptionsStatus(ctx, uas, realmURI, 503, 90*time.Second); code != 503 {
		s.Fatalf("OPTIONS %s: got %d (%v), want 503", realmURI, code, err)
	}
	s.Done()

	s = Step(t, "options-ip")
	if code, err := optionsStatus(ctx, uas, sbcURI); code != 200 {
		s.Fatalf("OPTIONS %s: got %d (%v), want 200 (only the realm is checked)", sbcURI, code, err)
	}
	s.Done()

	s = Step(t, "activate")
	active := true
	if err := client.UpdateSipGateway(ctx, gwSID, provision.SipGatewayUpdate{IsActive: &active}); err != nil {
		s.Fatalf("PUT is_active=true: %v", err)
	}
	s.Done()

	s = Step(t, "invite-active")
	rej = inviteStatus(t, ctx, uas, didURI, opts)
	if rej == nil || rej.StatusCode != 486 {
		s.Fatalf("INVITE from active gateway: got %v, want 486 from the app", rej)
	}
	s.Done()

	s = Step(t, "options-realm-active")
	if code, err := waitOptionsStatus(ctx, uas, realmURI, 200, 90*time.Second); code != 200 {
		s.Fatalf("OPTIONS %s after activate: got %d (%v), want 200", realmURI, code, err)
	}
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
