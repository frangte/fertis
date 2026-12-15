package device

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/url"
	"sync"
	"sync/atomic"
	"time"

	mqtt "github.com/eclipse/paho.mqtt.golang"
	"github.com/eclipse/paho.mqtt.golang/packets"

	"ferti/internal/sim/hal"
	"ferti/pkg/protocol"
)

// netLink is the device's network stack as the runtime sees it: hal.Link for
// the firmware plus the controls fault injection needs. mqttLink is the real
// one; tests use a fake.
type netLink interface {
	hal.Link
	Run(ctx context.Context)
	Kill()              // abrupt TCP close: no DISCONNECT, so the broker publishes the LWT
	SetBlocked(on bool) // true = no (re)connect attempts (net down / power off)
	State() string      // simapi.Conn.MQTT values
}

var errAuth = errors.New("mqtt: credentials rejected")

// mqttLink owns its own connect loop (paho auto-reconnect is off) so net.down
// can block reconnects and a credentials rejection can trigger re-provisioning.
type mqttLink struct {
	id     string
	log    *slog.Logger
	creds  func(ctx context.Context, rejected bool) (*Creds, string, error) // creds + broker URL
	onMsg  func(topic string, payload []byte)
	onConn func()
	onTx   func(topic string, payload []byte)

	connected atomic.Bool
	blocked   atomic.Bool
	state     atomic.Value // string

	mu      sync.Mutex
	client  mqtt.Client
	conn    net.Conn
	endSess func() // ends the current session (paho ignores reads failing with net.ErrClosed)
}

func (l *mqttLink) Connected() bool { return l.connected.Load() }

func (l *mqttLink) State() string {
	s, _ := l.state.Load().(string)
	if s == "" {
		return "connecting"
	}
	return s
}

func (l *mqttLink) Publish(topic string, qos byte, retained bool, payload []byte) bool {
	l.mu.Lock()
	c := l.client
	l.mu.Unlock()
	if !l.connected.Load() || c == nil {
		return false
	}
	c.Publish(topic, qos, retained, payload) // async; fw never waits on PUBACK
	l.onTx(topic, payload)
	return true
}

func (l *mqttLink) SetBlocked(on bool) { l.blocked.Store(on) }

func (l *mqttLink) Kill() {
	l.connected.Store(false) // flip first: fw buffers instead of publishing into a dying socket
	l.mu.Lock()
	if l.conn != nil {
		l.conn.Close()
	}
	end := l.endSess
	l.mu.Unlock()
	if end != nil {
		end()
	}
}

func (l *mqttLink) Run(ctx context.Context) {
	rejected := false
	backoff := time.Second
	for ctx.Err() == nil {
		if l.blocked.Load() {
			l.state.Store("down")
			sleep(ctx, 200*time.Millisecond)
			continue
		}
		creds, broker, err := l.creds(ctx, rejected)
		if err != nil {
			l.state.Store("provisioning")
			sleep(ctx, backoff)
			backoff = min(backoff*2, 10*time.Second)
			continue
		}
		rejected = false
		l.state.Store("connecting")
		err = l.session(ctx, creds, broker)
		if errors.Is(err, errAuth) {
			rejected = true
		}
		if err != nil && ctx.Err() == nil {
			l.log.Warn("mqtt session ended", "err", err)
		}
		if l.connected.Swap(false) || err == nil {
			backoff = time.Second // was connected: reconnect fast
		}
		if !l.blocked.Load() {
			l.state.Store("down")
		}
		sleep(ctx, backoff)
		backoff = min(backoff*2, 10*time.Second)
	}
}

// session connects once and blocks until the connection is lost or ctx ends.
func (l *mqttLink) session(ctx context.Context, cr *Creds, broker string) error {
	lost := make(chan struct{})
	var once sync.Once
	end := func() { once.Do(func() { close(lost) }) }
	l.mu.Lock()
	l.endSess = end
	l.mu.Unlock()
	opts := mqtt.NewClientOptions().
		AddBroker(broker).
		SetClientID(l.id).
		SetUsername(cr.MQTTUsername).
		SetPassword(cr.MQTTPassword).
		SetCleanSession(true). // commands queued while offline must not run late (e.g. a stale run_now)
		SetAutoReconnect(false).
		SetConnectRetry(false).
		SetKeepAlive(10*time.Second).
		SetConnectTimeout(5*time.Second).
		SetBinaryWill(protocol.Topic(l.id, protocol.TopicStatus), protocol.OfflinePayload, 1, true).
		SetCustomOpenConnectionFn(func(u *url.URL, _ mqtt.ClientOptions) (net.Conn, error) {
			c, err := net.DialTimeout("tcp", u.Host, 5*time.Second)
			if err == nil {
				l.mu.Lock()
				l.conn = c
				l.mu.Unlock()
			}
			return c, err
		}).
		SetConnectionLostHandler(func(_ mqtt.Client, err error) {
			l.log.Info("mqtt connection lost", "err", err)
			end()
		})

	c := mqtt.NewClient(opts)
	t := c.Connect()
	if !t.WaitTimeout(8 * time.Second) {
		c.Disconnect(0)
		return errors.New("mqtt: connect timeout")
	}
	if err := t.Error(); err != nil {
		if errors.Is(err, packets.ErrorRefusedBadUsernameOrPassword) || errors.Is(err, packets.ErrorRefusedNotAuthorised) {
			return errAuth
		}
		return err
	}
	cmdTopic := protocol.Topic(l.id, protocol.TopicCmd)
	st := c.Subscribe(cmdTopic, 1, func(_ mqtt.Client, m mqtt.Message) { l.onMsg(m.Topic(), m.Payload()) })
	// paho reports a refused subscription (SUBACK 0x80, e.g. the broker's ACL hook is down
	// while the backend restarts) only in Result(); without this check the device stays deaf.
	if !st.WaitTimeout(5*time.Second) || st.Error() != nil || st.(*mqtt.SubscribeToken).Result()[cmdTopic] == 0x80 {
		l.Kill()
		c.Disconnect(0)
		return errors.New("mqtt: subscribe failed")
	}
	l.mu.Lock()
	l.client = c
	l.mu.Unlock()
	if l.blocked.Load() { // net went down while we were connecting
		l.Kill()
		c.Disconnect(0)
		return nil
	}
	l.connected.Store(true)
	l.state.Store("connected")
	l.log.Info("mqtt connected", "broker", broker)
	l.onConn()

	select {
	case <-lost:
	case <-ctx.Done():
		l.Kill() // process exit = power cut: abrupt close so the LWT fires
	}
	l.connected.Store(false)
	c.Disconnect(0)
	return nil
}

func sleep(ctx context.Context, d time.Duration) {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
	case <-t.C:
	}
}
