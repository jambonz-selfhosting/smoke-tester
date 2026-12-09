package sip

import (
	"context"
	"fmt"
	"strings"

	"github.com/emiago/sipgo"
	"github.com/emiago/sipgo/sip"
)

// Options sends an out-of-dialog OPTIONS to dest (e.g. "sip:realm" or
// "sip:1.2.3.4") and returns the final response. transport defaults to the
// stack's transport.
func (s *Stack) Options(ctx context.Context, dest, transport string) (*sip.Response, error) {
	var uri sip.Uri
	if err := sip.ParseUri(dest, &uri); err != nil {
		return nil, fmt.Errorf("parse dest uri: %w", err)
	}
	if transport == "" {
		transport = nonEmpty(s.cfg.Transport, "tcp")
	}
	client, err := sipgo.NewClient(s.ua)
	if err != nil {
		return nil, fmt.Errorf("sip client: %w", err)
	}
	defer client.Close()
	req := sip.NewRequest(sip.OPTIONS, uri)
	req.SetTransport(strings.ToUpper(transport))
	req.SetBody(nil) // Content-Length: 0, required on stream transports
	return client.Do(ctx, req)
}

// ReceivedIP returns the address the peer saw res's request come from: the
// received= param on the top Via, or "" when the peer did not add one.
func ReceivedIP(res *sip.Response) string {
	if res == nil {
		return ""
	}
	via := res.Via()
	if via == nil {
		return ""
	}
	ip, _ := via.Params.Get("received")
	return ip
}
