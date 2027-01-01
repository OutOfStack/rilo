package vertica

import (
	"bufio"
	"context"
	"crypto/md5" //nolint:gosec // The server chooses the hash of the password.
	"crypto/sha512"
	"crypto/tls"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"io"
	"net"
	"os"
	"slices"
	"strconv"
	"time"

	"github.com/outofstack/rilo/internal/profiles"
	"github.com/vertica/vertica-sql-go/common"
	"github.com/vertica/vertica-sql-go/msgs"
)

const (
	protocolVersion = 0x0003000F // 3.15, as in the official driver.
	maxMessage      = 64 << 20   // Vertica limits a row to about 32 MB. Binary values are escaped and take more.
	// How long a cancelled statement may take to end before its connection is closed.
	cancelGrace = 5 * time.Second
)

var (
	errNoTLS      = errors.New("the server does not offer TLS")
	errAuthMethod = errors.New("the server asks for an authentication method that Rilo does not support. Use a password")
	errMessage    = errors.New("unexpected answer from the server")
	errLocalData  = errors.New("Files of this computer are not sent to the server. Import a CSV file into a table, or use a file on the server.") //nolint:revive,staticcheck // Shown as is.
)

// session is one connection to a server. It uses the messages of the official driver, but not its connection:
// that one turns NUMERIC into a float and keeps every row of a result in memory.
type session struct {
	conn   net.Conn
	in     *bufio.Reader
	target profiles.Target
	tls    *tls.Config // Nil without TLS.
	pid    uint32
	key    uint32
	tx     byte // I (idle) or T (in a transaction).
	// autocommit is on unless a statement turned it off. The server ignores BEGIN while it is on.
	autocommit bool
	closed     bool
}

// serverError is an error that the server reports.
type serverError struct{ *msgs.BEErrorMsg }

func (e serverError) Error() string { return e.Message }

// dial opens a connection, with TLS if config is set.
func dial(ctx context.Context, t profiles.Target, config *tls.Config) (net.Conn, error) {
	var d net.Dialer
	conn, err := d.DialContext(ctx, "tcp", net.JoinHostPort(t.Host, strconv.Itoa(int(t.Port))))
	if err != nil || config == nil {
		return conn, err
	}
	secure := tls.Client(conn, config)
	if err = startTLS(ctx, conn, secure); err != nil {
		_ = conn.Close()
		return nil, err
	}
	return secure, nil
}

func startTLS(ctx context.Context, conn net.Conn, secure *tls.Conn) error {
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	if err := write(conn, &msgs.FESSLMsg{}); err != nil {
		return err
	}
	// Read only the answer. Whatever follows it belongs to the TLS connection.
	answer := []byte{0}
	if _, err := io.ReadFull(conn, answer); err != nil {
		return err
	}
	if answer[0] != 'S' {
		return errNoTLS
	}
	return secure.HandshakeContext(ctx)
}

// open connects and logs in. The context bounds only this.
func open(ctx context.Context, t profiles.Target, config *tls.Config) (*session, error) {
	conn, err := dial(ctx, t, config)
	if err != nil {
		return nil, err
	}
	s := &session{conn: conn, in: bufio.NewReader(conn), target: t, tls: config}
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	if err = s.login(); err != nil {
		_ = conn.Close()
		return nil, err
	}
	return s, nil
}

// malformed turns a panic into an error. The driver does not check the length of what it reads.
func malformed(err *error) {
	if recover() != nil {
		*err = errMessage
	}
}

func (s *session) login() (err error) {
	defer malformed(&err)
	err = write(s.conn, &msgs.FEStartupMsg{
		ProtocolVersion: protocolVersion, DriverName: "Rilo", DriverVersion: "0", SessionID: "Rilo",
		Username: s.target.Username, Database: s.target.Database, ClientPID: os.Getpid(), Autocommit: "on",
	})
	if err != nil {
		return err
	}
	for {
		msg, err := s.receive()
		if err != nil {
			return err
		}
		switch msg := msg.(type) {
		case *msgs.BEAuthenticationMsg:
			if err = s.authenticate(msg); err != nil {
				return err
			}
		case *msgs.BEKeyDataMsg:
			s.pid, s.key = msg.BackendPID, msg.CancelKey
		case *msgs.BEErrorMsg:
			return serverError{msg}
		case *msgs.BEReadyForQueryMsg:
			s.tx, s.autocommit = msg.TransactionState, true
			return nil
		}
	}
}

func (s *session) authenticate(msg *msgs.BEAuthenticationMsg) error {
	password, salt := s.target.Password, msg.ExtraAuthData
	switch {
	case msg.Response == common.AuthenticationOK:
		return nil
	case msg.Response == common.AuthenticationCleartextPassword:
	case msg.Response == common.AuthenticationMD5Password && len(salt) >= 4:
		hash := func(text string) string {
			sum := md5.Sum([]byte(text)) //nolint:gosec // The server chooses the hash of the password.
			return hex.EncodeToString(sum[:])
		}
		password = "md5" + hash(hash(password+s.target.Username)+string(salt[:4]))
	case msg.Response == common.AuthenticationSHA512Password && len(salt) >= 8:
		hash := func(text string) string {
			sum := sha512.Sum512([]byte(text))
			return hex.EncodeToString(sum[:])
		}
		// The first four bytes belong to this connection, a length follows, and the rest to the user.
		password = "sha512" + hash(hash(password+string(salt[8:]))+string(salt[:4]))
	default:
		return errAuthMethod
	}
	return write(s.conn, &msgs.FEPasswordMsg{PasswordData: password})
}

func write(w io.Writer, list ...msgs.FrontEndMsg) error {
	var data []byte
	for _, msg := range list {
		body, tag := msg.Flatten()
		if tag != 0 {
			data = append(data, tag)
		}
		data = binary.BigEndian.AppendUint32(data, uint32(len(body)+4)) //nolint:gosec // Every message is far below 4 GB.
		data = append(data, body...)
	}
	_, err := w.Write(data)
	return err
}

//nolint:ireturn // The driver returns this interface.
func (s *session) receive() (msgs.BackEndMsg, error) {
	var header [5]byte
	if _, err := io.ReadFull(s.in, header[:]); err != nil {
		return nil, err
	}
	size := int64(binary.BigEndian.Uint32(header[1:])) - 4
	if size < 0 || size > maxMessage {
		return nil, errMessage
	}
	body := make([]byte, size)
	if _, err := io.ReadFull(s.in, body); err != nil {
		return nil, err
	}
	// After their own number, columns and parameters have the number of user types, each of at least 5 bytes.
	// The driver reserves memory for that number without a check. A description of nothing is only 2 bytes long.
	if (header[0] == 'T' || header[0] == 't') && size != 2 && (size < 6 || int64(binary.BigEndian.Uint32(body[2:])) > size/5) {
		return nil, errMessage
	}
	return msgs.CreateBackEndMsg(header[0], body)
}

// send runs a request and passes its answers to each until the server is ready for the next one.
// If the server asks for the rows of a COPY, it gets data. Nil refuses any data from this computer.
// It closes the session if the server does not become ready, because nothing else is safe then.
func (s *session) send(ctx context.Context, each func(msgs.BackEndMsg), data []byte, request ...msgs.FrontEndMsg) error {
	if s.closed {
		return net.ErrClosed
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	cancelled := make(chan struct{})
	stop := context.AfterFunc(ctx, func() { //nolint:contextcheck // The cancel request must work although ctx has ended.
		defer close(cancelled)
		_ = s.conn.SetDeadline(time.Now().Add(cancelGrace))
		s.cancel()
	})
	err := s.exchange(each, data, request)
	if !stop() {
		<-cancelled // Otherwise it could stop the next statement.
		_ = s.conn.SetDeadline(time.Time{})
	}
	if _, ok := errors.AsType[serverError](err); err != nil && !ok && !errors.Is(err, errLocalData) {
		s.close()
	}
	return err
}

func (s *session) exchange(each func(msgs.BackEndMsg), data []byte, request []msgs.FrontEndMsg) (err error) {
	defer malformed(&err)
	if err = write(s.conn, request...); err != nil {
		return err
	}
	var failure error
	for {
		msg, err := s.receive()
		if err != nil {
			return err
		}
		switch msg := msg.(type) {
		case *msgs.BEErrorMsg:
			if failure == nil {
				failure = serverError{msg}
			}
		case *msgs.BEParamStatusMsg:
			if msg.ParamName == "auto_commit" {
				s.autocommit = msg.ParamValue == "on"
			}
		case *msgs.BEReadyForQueryMsg:
			s.tx = msg.TransactionState
			return failure
		case *msgs.BEInitSTDINLoadMsg, *msgs.BEVerifyLoadFilesMsg, *msgs.BELoadNewFileMsg:
			if data != nil {
				err = s.load(data)
			} else {
				// The server must not choose which files of this computer to read. It ignores the first sync message.
				failure = errLocalData
				err = write(s.conn, &msgs.FELoadFailMsg{}, &msgs.FESyncMsg{})
			}
			if err != nil {
				return err
			}
		default:
			each(msg)
		}
	}
}

func (s *session) load(data []byte) error {
	for part := range slices.Chunk(data, 64<<10) {
		if err := write(s.conn, &msgs.FELoadDataMsg{Data: part, UsedBytes: len(part)}); err != nil {
			return err
		}
	}
	return write(s.conn, &msgs.FELoadDoneMsg{})
}

// cancel asks the server to stop the running statement and waits until it has read the request.
func (s *session) cancel() {
	deadline := time.Now().Add(cancelGrace)
	ctx, stop := context.WithDeadline(context.Background(), deadline)
	defer stop()
	conn, err := dial(ctx, s.target, s.tls)
	if err != nil {
		return
	}
	defer func() { _ = conn.Close() }()
	_ = conn.SetDeadline(deadline)
	if write(conn, &msgs.FECancelMsg{PID: s.pid, Key: s.key}) == nil {
		_, _ = io.Copy(io.Discard, conn)
	}
}

func (s *session) close() {
	if s.closed {
		return
	}
	s.closed = true
	_ = s.conn.SetDeadline(time.Now().Add(time.Second))
	_ = write(s.conn, &msgs.FETerminateMsg{})
	_ = s.conn.Close()
}
