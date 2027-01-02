package vertica_test

import (
	"context"
	"crypto/tls"
	"encoding/binary"
	"encoding/pem"
	"io"
	"net"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/outofstack/rilo/internal/engine"
	"github.com/outofstack/rilo/internal/engine/vertica"
	"github.com/outofstack/rilo/internal/profiles"
	"github.com/stretchr/testify/require"
)

const (
	startTLS = 80877103
	cancel   = 80877102
	ready    = "Z\x00\x00\x00\x05I"
)

// message reads the next message of a client. The first one of a connection has no tag.
func message(conn io.Reader, tagged bool) (tag byte, body []byte, err error) {
	header := make([]byte, 5)
	if !tagged {
		header = header[:4]
	}
	if _, err = io.ReadFull(conn, header); err != nil {
		return 0, nil, err
	}
	if tagged {
		tag, header = header[0], header[1:]
	}
	body = make([]byte, binary.BigEndian.Uint32(header)-4)
	_, err = io.ReadFull(conn, body)
	return tag, body, err
}

// answer builds a message of the server.
func answer(tag, body string) string {
	return tag + string(binary.BigEndian.AppendUint32(nil, uint32(len(body)+4))) + body
}

// describe announces n text columns.
func describe(n int) string {
	column := "a\x00" + strings.Repeat("\x00", 11) + "\x00\x00\x00\x09" + strings.Repeat("\x00", 12)
	return answer("T", "\x00"+string(rune(n))+"\x00\x00\x00\x00"+strings.Repeat(column, n))
}

func row(values ...string) string {
	body := []byte{0, byte(len(values))}
	for _, v := range values {
		body = append(binary.BigEndian.AppendUint32(body, uint32(len(v))), v...)
	}
	return answer("D", string(body))
}

// serve starts a server that accepts only TLS and any login. It sends one of the answers to each request
// and then waits for a cancel request. The first channel closes when it starts to wait, the second one with that request
// if it has the right key.
func serve(t *testing.T, answers ...string) (target profiles.Target, waiting, cancelled chan struct{}) {
	t.Helper()
	web := httptest.NewTLSServer(nil) // It has a certificate for 127.0.0.1.
	t.Cleanup(web.Close)
	listener, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { _ = listener.Close() })
	waiting, cancelled = make(chan struct{}), make(chan struct{})
	handle := func(plain net.Conn) {
		defer func() { _ = plain.Close() }()
		if _, body, e := message(plain, false); e != nil || binary.BigEndian.Uint32(body) != startTLS {
			return
		}
		_, _ = plain.Write([]byte("S"))
		conn := tls.Server(plain, &tls.Config{Certificates: web.TLS.Certificates, MinVersion: tls.VersionTLS12})
		_, body, e := message(conn, false)
		if e != nil {
			return
		}
		if binary.BigEndian.Uint32(body) == cancel {
			if string(body[4:]) == "\x00\x00\x00\x07\x00\x00\x00\x08" {
				close(cancelled)
			}
			return
		}
		_, _ = conn.Write([]byte("R\x00\x00\x00\x08\x00\x00\x00\x00" + "K\x00\x00\x00\x0c\x00\x00\x00\x07\x00\x00\x00\x08" + ready))
		for {
			tag, _, e := message(conn, true)
			if e != nil {
				return
			}
			if tag != 'S' {
				continue
			}
			if len(answers) == 0 {
				close(waiting)
				<-cancelled
				return
			}
			_, _ = conn.Write([]byte(answers[0] + ready))
			answers = answers[1:]
		}
	}
	go func() {
		for {
			conn, e := listener.Accept()
			if e != nil {
				return
			}
			go handle(conn)
		}
	}()
	target = profiles.Target{Password: "disposable", CA: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: web.Certificate().Raw})}
	target.Host, target.Port = "127.0.0.1", uint16(listener.Addr().(*net.TCPAddr).Port) //nolint:forcetypeassert // A TCP port.
	// The first TLS handshake can take seconds on a busy machine.
	target.Username, target.Database, target.TLS, target.CAFile, target.ConnectSeconds = "a", "b", true, "ca.crt", 30
	return target, waiting, cancelled
}

func Test_Connect_CancelUsesTLS(t *testing.T) {
	t.Parallel()
	target, waiting, cancelled := serve(t)
	ctx, stop := context.WithCancel(t.Context())
	go func() {
		<-waiting
		stop()
	}()
	_, _, err := vertica.Connect(ctx, target)
	require.Error(t, err)
	select {
	case <-cancelled:
	case <-time.After(10 * time.Second):
		t.Fatal("no cancel request over TLS")
	}
}

func Test_Connect_MalformedAnswer(t *testing.T) {
	t.Parallel()
	for name, text := range map[string]string{
		"a row without columns":        row(),
		"a row before its description": row() + describe(4),
		"too few columns":              describe(1) + row("a"),
		"two billion user types":       answer("T", "\x00\x00\x7f\xff\xff\xff"),
	} {
		target, _, _ := serve(t, text)
		_, _, err := vertica.Connect(t.Context(), target)
		require.EqualError(t, err, "could not verify the connected database", name)
	}
}

func Test_Run_MalformedAnswer(t *testing.T) {
	t.Parallel()
	for name, text := range map[string]string{
		"":                      describe(1) + row("a"),
		"more values":           describe(1) + row("a", "b"),
		"fewer values":          describe(2) + row("a"),
		"a second description":  describe(1) + row("a") + describe(1),
		"a value cut off":       describe(1) + answer("D", "\x00\x01\x00\x00\x00\x02a"),
		"a length cut off":      describe(1) + answer("D", "\x00\x01\x00\x00"),
		"a value of size minus": describe(1) + answer("D", "\x00\x01\xff\xff\xff\xf0a"),
	} {
		target, _, _ := serve(t, describe(4)+row("a", "b", "public", "Vertica Analytic Database v1"), text)
		target.QuerySeconds = 5
		conn, _, err := vertica.Connect(t.Context(), target)
		require.NoError(t, err)
		out := conn.Run(t.Context(), []string{"SELECT 1"}, engine.NewPreview(5), false)
		conn.Close(t.Context())
		if name == "" {
			require.Empty(t, out.Error)
			require.Equal(t, "a", *out.Results[0].Rows[0][0])
			continue
		}
		require.Equal(t, "Session lost. Outcome unknown. Check the server before retrying.", out.Error, name)
		require.True(t, out.Closed, name)
		require.Empty(t, out.Results, name)
	}
}
