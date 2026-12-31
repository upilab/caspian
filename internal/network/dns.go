// The DNS forwarder.
//
// It answers the guest's queries with the host's resolver, only for names the allow rules mention
// and the service hosts, and records the answers in the instance's name table.
//
// Key responsibilities:
//
//   - Refusals: a question for a name no rule mentions gets REFUSED without asking the host's
//     resolver.
//   - Answers: asked over UDP, again over TCP when truncated; every address at the end of a CNAME
//     chain maps to the name asked for.

package network

import (
	"errors"
	"fmt"
	"net"
	"net/netip"
	"time"

	"golang.org/x/net/dns/dnsmessage"

	"caspian/internal/protocol"
)

// dnsTimeout bounds one exchange with the host's resolver.
const dnsTimeout = 5 * time.Second

// DNS answers the guest's DNS queries.
type DNS struct {
	Rules    []Rule
	Names    *NameTable
	Log      *Logger
	Upstream string // the host's resolver, host:port
}

// Answer returns the response to one DNS query. Questions for names that no
// allow rule mentions get REFUSED, without asking the host's resolver.
func (d *DNS) Answer(query []byte) ([]byte, error) {
	var parser dnsmessage.Parser
	header, err := parser.Start(query)
	if err != nil {
		return nil, fmt.Errorf("parse DNS query: %w", err)
	}
	question, err := parser.Question()
	if err != nil {
		return nil, fmt.Errorf("parse DNS question: %w", err)
	}
	// One question per query, as every resolver sends: a second one would
	// reach the host's resolver without being checked.
	if _, err := parser.Question(); !errors.Is(err, dnsmessage.ErrSectionDone) {
		d.Log.Log(Event{Kind: "dns", Decision: "blocked", Name: normalizeName(question.Name.String()),
			Reason: "a query with more than one question"})
		return refused(header, question)
	}
	name := normalizeName(question.Name.String())
	if !AllowsName(d.Rules, name) {
		d.Log.Log(Event{Kind: "dns", Decision: "blocked", Name: name, Reason: "no allow rule names it"})
		return refused(header, question)
	}
	response, err := exchange(d.Upstream, query)
	if err != nil {
		d.Log.Log(Event{Kind: "dns", Decision: "failed", Name: name, Reason: err.Error()})
		return nil, err
	}
	d.Names.Record(name, addressesIn(response))
	d.Log.Log(Event{Kind: "dns", Decision: "allowed", Name: name})
	return response, nil
}

// refused builds a REFUSED response to the query's question.
func refused(header dnsmessage.Header, question dnsmessage.Question) ([]byte, error) {
	msg := dnsmessage.Message{
		Header: dnsmessage.Header{ID: header.ID, Response: true, OpCode: header.OpCode,
			RecursionDesired: header.RecursionDesired, RecursionAvailable: true, RCode: dnsmessage.RCodeRefused},
		Questions: []dnsmessage.Question{question},
	}
	return msg.Pack()
}

// addressesIn returns the IPv4 and IPv6 addresses in a response's answers,
// whatever CNAME chain led to them, so they all map to the name asked for.
func addressesIn(response []byte) []netip.Addr {
	var msg dnsmessage.Message
	if err := msg.Unpack(response); err != nil {
		return nil
	}
	var addrs []netip.Addr
	for _, answer := range msg.Answers {
		switch body := answer.Body.(type) {
		case *dnsmessage.AResource:
			addrs = append(addrs, netip.AddrFrom4(body.A))
		case *dnsmessage.AAAAResource:
			addrs = append(addrs, netip.AddrFrom16(body.AAAA))
		}
	}
	return addrs
}

// exchange sends query to the resolver over UDP and returns its response,
// asking again over TCP when the answer was truncated.
func exchange(upstream string, query []byte) ([]byte, error) {
	conn, err := net.DialTimeout("udp", upstream, dnsTimeout)
	if err != nil {
		return nil, err
	}
	defer func() { _ = conn.Close() }()
	_ = conn.SetDeadline(time.Now().Add(dnsTimeout))
	if _, err := conn.Write(query); err != nil {
		return nil, err
	}
	buf := make([]byte, 65535)
	n, err := conn.Read(buf)
	if err != nil {
		return nil, err
	}
	response := buf[:n]
	var parser dnsmessage.Parser
	if header, err := parser.Start(response); err == nil && header.Truncated {
		return exchangeTCP(upstream, query)
	}
	return response, nil
}

// exchangeTCP sends query to the resolver over TCP.
func exchangeTCP(upstream string, query []byte) ([]byte, error) {
	conn, err := net.DialTimeout("tcp", upstream, dnsTimeout)
	if err != nil {
		return nil, err
	}
	defer func() { _ = conn.Close() }()
	_ = conn.SetDeadline(time.Now().Add(dnsTimeout))
	if err := protocol.WriteDNSMessage(conn, query); err != nil {
		return nil, err
	}
	return protocol.ReadDNSMessage(conn)
}
