package gateway

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"time"

	"github.com/redis/go-redis/v9"
)

const redisTimeout = 2 * time.Second

var (
	redisNamespace = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)
	redisEnvName   = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]*$`)
)

type redisConfig struct {
	Addr        string
	Namespace   string
	KeyEnv      string `yaml:"keyEnv"`
	Username    string
	PasswordEnv string `yaml:"passwordEnv"`
	TLS         bool
}

func (settings redisConfig) validate() error {
	_, _, err := settings.options()
	return err
}

func (settings redisConfig) options() (*redis.Options, cipher.AEAD, error) {
	host, port, err := net.SplitHostPort(settings.Addr)
	number, portErr := strconv.ParseUint(port, 10, 16)
	ip := net.ParseIP(host)
	if err != nil || portErr != nil || number == 0 || ip == nil && !hostname.MatchString(host) {
		return nil, nil, errors.New("invalid session.redis.addr")
	}
	if !redisNamespace.MatchString(settings.Namespace) {
		return nil, nil, errors.New("invalid session.redis.namespace")
	}
	options := &redis.Options{
		Addr: settings.Addr, Username: settings.Username,
		DialTimeout: redisTimeout, PoolTimeout: redisTimeout,
		ReadTimeout: redisTimeout, WriteTimeout: redisTimeout,
		ContextTimeoutEnabled: true, DialerRetries: 1, MaxRetries: -1,
	}
	if settings.TLS {
		options.TLSConfig = &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}
	} else if !ip.IsLoopback() && host != "localhost" {
		return nil, nil, errors.New("session.redis.tls required outside loopback")
	}
	if settings.PasswordEnv != "" || settings.Username != "" {
		if !redisEnvName.MatchString(settings.PasswordEnv) || settings.PasswordEnv == settings.KeyEnv {
			return nil, nil, errors.New("invalid session.redis.passwordEnv")
		}
		options.Password = os.Getenv(settings.PasswordEnv)
		if options.Password == "" {
			return nil, nil, errors.New("empty session.redis.passwordEnv value")
		}
	}
	key, err := base64.StdEncoding.Strict().DecodeString(os.Getenv(settings.KeyEnv))
	if !redisEnvName.MatchString(settings.KeyEnv) || err != nil || len(key) != 32 {
		return nil, nil, errors.New("session.redis.keyEnv must reference a base64-encoded 32-byte key")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, nil, err
	}
	aead, err := cipher.NewGCMWithRandomNonce(block)
	return options, aead, err
}

type redisSessions struct {
	client *redis.Client
	sub    *redis.PubSub
	aead   cipher.AEAD
	prefix string
}

func newRedisSessions(settings redisConfig, ttl time.Duration) (*sessions, error) {
	options, aead, err := settings.options()
	if err != nil {
		return nil, err
	}
	if ttl < time.Millisecond {
		return nil, errors.New("invalid Redis session TTL")
	}
	backend := &redisSessions{
		client: redis.NewClient(options), aead: aead,
		prefix: "bonda:" + settings.Namespace + ":",
	}
	ctx, cancel := context.WithTimeout(context.Background(), redisTimeout)
	defer cancel()
	channel := backend.prefix + "revoked"
	backend.sub = backend.client.Subscribe(ctx, channel)
	reply, err := backend.sub.ReceiveTimeout(ctx, redisTimeout)
	ack, ok := reply.(*redis.Subscription)
	if err != nil || !ok || ack.Kind != "subscribe" || ack.Channel != channel {
		backend.close()
		return nil, errors.New("cannot subscribe to Redis session revocations")
	}
	store := newSessions(ttl)
	store.redis = backend
	messages := backend.sub.Channel()
	go func() {
		for message := range messages {
			store.notify(message.Payload)
		}
	}()
	return store, nil
}

func (backend *redisSessions) close() {
	backend.sub.Close()
	backend.client.Close()
}

type redisRecord struct {
	Service     string
	Credentials http.Header
	User        string
	Tenant      string
	Expires     time.Time
}

func sessionDigest(key string) string {
	digest := sha256.Sum256([]byte(key))
	return base64.RawURLEncoding.EncodeToString(digest[:])
}

func (backend *redisSessions) load(ctx context.Context, key string) (*session, error) {
	ctx, cancel := context.WithTimeout(ctx, redisTimeout)
	defer cancel()
	name := backend.prefix + sessionDigest(key)
	data, err := backend.client.Get(ctx, name).Bytes()
	if errors.Is(err, redis.Nil) {
		return nil, nil
	}
	if err != nil {
		return nil, errSessionStore
	}
	plaintext, err := backend.aead.Open(nil, nil, data, []byte(name))
	var record redisRecord
	if err != nil || json.Unmarshal(plaintext, &record) != nil ||
		record.Service == "" || record.User == "" || len(record.Credentials) == 0 || record.Expires.IsZero() {
		return nil, errSessionStore
	}
	if !time.Now().Before(record.Expires) {
		return nil, nil
	}
	return &session{
		key: key, service: record.Service, credentials: record.Credentials,
		subject: identity{user: record.User, tenant: record.Tenant}, expires: record.Expires,
	}, nil
}

const rotateSession = `
if #KEYS == 2 and redis.call("EXISTS", KEYS[2]) == 0 then return 0 end
if not redis.call("SET", KEYS[1], ARGV[1], "PX", ARGV[2], "NX") then return 0 end
if #KEYS == 2 then
    redis.call("DEL", KEYS[2])
    redis.call("PUBLISH", ARGV[3], ARGV[4])
end
return 1`

func (backend *redisSessions) save(ctx context.Context, entry, previous *session) error {
	name := backend.prefix + sessionDigest(entry.key)
	data, err := json.Marshal(redisRecord{
		Service: entry.service, Credentials: entry.credentials,
		User: entry.subject.user, Tenant: entry.subject.tenant, Expires: entry.expires,
	})
	if err != nil {
		return errSessionStore
	}
	sealed := backend.aead.Seal(nil, nil, data, []byte(name))
	keys := []string{name}
	var oldDigest string
	if previous != nil {
		oldDigest = sessionDigest(previous.key)
		keys = append(keys, backend.prefix+oldDigest)
	}
	ctx, cancel := context.WithTimeout(ctx, redisTimeout)
	defer cancel()
	result, err := backend.client.Eval(ctx, rotateSession, keys, sealed,
		time.Until(entry.expires).Milliseconds(), backend.prefix+"revoked", oldDigest).Int()
	if err != nil || result != 1 {
		return errSessionStore
	}
	return nil
}

func (backend *redisSessions) revoke(digest string) error {
	ctx, cancel := context.WithTimeout(context.Background(), redisTimeout)
	defer cancel()
	const script = `redis.call("DEL", KEYS[1]); return redis.call("PUBLISH", ARGV[1], ARGV[2])`
	if backend.client.Eval(ctx, script, []string{backend.prefix + digest}, backend.prefix+"revoked", digest).Err() != nil {
		return errSessionStore
	}
	return nil
}
