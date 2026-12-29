package grpctransport

import (
	"context"
	"encoding/hex"
	"errors"
	"io"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	agentdv1 "github.com/bdobrica/ThinkPixelAR/api/agentd/v1"
	"github.com/bdobrica/ThinkPixelAR/internal/adapters/sandboxtransport/protocol"
	transport "github.com/bdobrica/ThinkPixelAR/internal/ports/sandboxtransport"
	"github.com/bdobrica/ThinkPixelAR/internal/primitives"
	"golang.org/x/time/rate"
	"google.golang.org/protobuf/proto"
)

type wire interface {
	Send(*agentdv1.Envelope) error
	Recv() (*agentdv1.Envelope, error)
}

// Session owns one stream, not authoritative lifecycle state. One send and one
// receive may run concurrently. It never queues frames or logs payloads.
type Session struct {
	ctx                context.Context
	cancel             context.CancelFunc
	stream             wire
	welcome            *agentdv1.Welcome
	peer               transport.Peer // Verified TLS client identity on the server side only.
	server             bool
	check              func(context.Context, *agentdv1.Envelope) error
	sendMu, recvMu     sync.Mutex
	sendRate, recvRate *rate.Limiter
	close              func()
	activity           chan struct{}
	once               sync.Once
	failure            atomic.Pointer[string]
}

func (s *Session) Peer() transport.Peer { return s.peer }

func (s *Session) Context() context.Context   { return s.ctx }
func (s *Session) Welcome() *agentdv1.Welcome { return proto.Clone(s.welcome).(*agentdv1.Welcome) }

// FailureReason reports the first local transport fault using a fixed category.
// It contains no peer data and does not establish a command or turn outcome.
func (s *Session) FailureReason() string {
	if reason := s.failure.Load(); reason != nil {
		return *reason
	}
	return ""
}

func (s *Session) fail(reason string) {
	s.failure.CompareAndSwap(nil, &reason)
	s.Close()
}

func (s *Session) Close() {
	s.once.Do(func() {
		s.cancel()
		if s.close != nil {
			s.close()
		}
	})
}
func (s *Session) Send(frame *agentdv1.Envelope) error {
	if !s.sendMu.TryLock() {
		return ErrTransport
	}
	defer s.sendMu.Unlock()
	if s.sendRate == nil || !s.sendRate.Allow() {
		s.fail("send_rate")
		return ErrTransport
	}
	if !s.valid(frame, s.server) {
		s.fail("send_frame")
		return ErrTransport
	}
	copy := proto.Clone(frame).(*agentdv1.Envelope)
	if s.authorize(copy) != nil {
		s.fail("send_authorization")
		return ErrTransport
	}
	_, err := bounded(s.ctx, s.window(), func() (struct{}, error) { return struct{}{}, s.stream.Send(copy) })
	if err != nil {
		s.fail("send_io")
		return ErrTransport
	}
	return nil
}
func (s *Session) Recv() (*agentdv1.Envelope, error) {
	if !s.recvMu.TryLock() {
		return nil, ErrTransport
	}
	defer s.recvMu.Unlock()
	frame, err := bounded(s.ctx, s.window(), s.stream.Recv)
	if err != nil {
		switch {
		case errors.Is(err, io.EOF):
			s.fail("peer_closed")
		case s.ctx.Err() != nil:
			// A local close or a previously recorded fault already ended it.
			s.Close()
		case errors.Is(err, ErrTransport):
			s.fail("receive_timeout")
		default:
			s.fail("receive_io")
		}
		return nil, ErrTransport
	}
	if s.recvRate == nil || !s.recvRate.Allow() {
		s.fail("receive_rate")
		return nil, ErrTransport
	}
	if !s.valid(frame, !s.server) {
		s.fail("receive_frame")
		return nil, ErrTransport
	}
	if s.authorize(frame) != nil {
		s.fail("receive_authorization")
		return nil, ErrTransport
	}
	if s.activity != nil {
		select {
		case s.activity <- struct{}{}:
		default:
		}
	}
	return proto.Clone(frame).(*agentdv1.Envelope), nil
}
func (s *Session) authorize(frame *agentdv1.Envelope) error {
	if s.ctx.Err() != nil {
		return ErrTransport
	}
	_, err := bounded(s.ctx, s.window(), func() (struct{}, error) { return struct{}{}, s.check(s.ctx, proto.Clone(frame).(*agentdv1.Envelope)) })
	return err
}
func (s *Session) window() time.Duration {
	return time.Duration(s.welcome.Limits.LivenessWindowMs) * time.Millisecond
}
func (s *Session) valid(f *agentdv1.Envelope, fromServer bool) bool {
	if f == nil || !protocol.KnownFields(f) || proto.Size(f) > int(s.welcome.Limits.FrameBytes) || f.Major != s.welcome.Major || f.Minor != s.welcome.Minor || f.ConnectionId != s.welcome.ConnectionId || f.ConnectionEpoch != s.welcome.ConnectionEpoch || f.Sequence == 0 || !proto.Equal(f.Binding, s.welcome.Binding) {
		return false
	}
	if _, err := primitives.ParseID(f.MessageId); err != nil {
		return false
	}
	switch body := f.Body.(type) {
	case *agentdv1.Envelope_Command:
		c := body.Command
		if c == nil {
			return false
		}
		if c.Kind != agentdv1.Command_STATUS {
			if _, err := primitives.ParseID(f.OperationId); err != nil {
				return false
			}
			if !requestDigest(f.RequestDigest) || f.SentUnixMs <= 0 || f.DeadlineUnixMs <= f.SentUnixMs || f.DeadlineUnixMs <= time.Now().UnixMilli() {
				return false
			}
		}
		return fromServer && c.Kind >= agentdv1.Command_START && c.Kind <= agentdv1.Command_SIGNAL && len(c.Payload) <= int(s.welcome.Limits.CommandBytes) && !(len(c.Payload) > 0 && c.ArtifactReference != "")
	case *agentdv1.Envelope_Observation:
		o := body.Observation
		if fromServer || o == nil || o.Kind < agentdv1.Observation_PROCESS_STATUS || o.Kind > agentdv1.Observation_DIAGNOSTIC {
			return false
		}
		max := s.welcome.Limits.EventBytes
		if o.Kind == agentdv1.Observation_DIAGNOSTIC {
			max = s.welcome.Limits.DiagnosticBytes
		}
		return len(o.Payload) <= int(max) && !(len(o.Payload) > 0 && o.ArtifactReference != "")
	case *agentdv1.Envelope_Heartbeat:
		return !fromServer && body.Heartbeat != nil && body.Heartbeat.ProcessState >= agentdv1.Heartbeat_ABSENT && body.Heartbeat.ProcessState <= agentdv1.Heartbeat_FAILED
	case *agentdv1.Envelope_Acknowledgement:
		return body.Acknowledgement != nil && body.Acknowledgement.EventCredit <= s.welcome.Limits.BufferedEvents
	case *agentdv1.Envelope_Failure:
		return body.Failure != nil && body.Failure.Code >= agentdv1.Failure_INCOMPATIBLE && body.Failure.Code <= agentdv1.Failure_OUTCOME_UNKNOWN
	case *agentdv1.Envelope_Rotation:
		r := body.Rotation
		if r == nil || !slices.Contains(s.welcome.Capabilities, "rotation.v1") {
			return false
		}
		if !fromServer {
			return r.Kind == agentdv1.Rotation_REQUEST && len(r.CertificatePem) == 0 && len(r.PrivateKeyPem) == 0 && r.ExpiresUnixMs == 0
		}
		return r.Kind == agentdv1.Rotation_ISSUED && len(r.CertificatePem) > 0 && len(r.CertificatePem) <= 16<<10 && len(r.PrivateKeyPem) > 0 && len(r.PrivateKeyPem) <= 4<<10 && r.ExpiresUnixMs > time.Now().UnixMilli() && r.ExpiresUnixMs <= time.Now().Add(15*time.Minute).UnixMilli()
	default:
		return false
	}
}
func bounded[T any](ctx context.Context, limit time.Duration, call func() (T, error)) (T, error) {
	var zero T
	if ctx.Err() != nil {
		return zero, ErrTransport
	}
	type result struct {
		value T
		err   error
	}
	done := make(chan result, 1)
	go func() { v, err := call(); done <- result{v, err} }()
	timer := time.NewTimer(limit)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return zero, ErrTransport
	case <-timer.C:
		return zero, ErrTransport
	case r := <-done:
		return r.value, r.err
	}
}

func requestDigest(s string) bool {
	if len(s) != 71 || !strings.HasPrefix(s, "sha256:") || strings.ToLower(s) != s {
		return false
	}
	_, err := hex.DecodeString(s[7:])
	return err == nil
}

// watch requires peer application traffic, not merely local writes or TCP ACKs.
// Heartbeat production is a later supervisor responsibility; quiet peers close.
func (s *Session) watch() {
	s.activity = make(chan struct{}, 1)
	go func() {
		defer s.Close()
		timer := time.NewTimer(s.window())
		defer timer.Stop()
		for {
			select {
			case <-s.ctx.Done():
				return
			case <-timer.C:
				s.fail("liveness_timeout")
				return
			case <-s.activity:
				timer.Reset(s.window())
			}
		}
	}()
}
