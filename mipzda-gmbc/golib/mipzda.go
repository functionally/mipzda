// Package mipzda is a Gemini-over-I2P client library designed for use with
// gomobile bind. It exposes a Client that manages a persistent SAM stream
// session and fetches Gemini documents, returning them as structured Document
// objects that Kotlin/Compose can render.
package mipzda

import (
	"bytes"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"fmt"
	"net"
	neturl "net/url"
	"strings"
	"sync"
	"time"

	"github.com/go-i2p/i2pkeys"
	"github.com/go-i2p/sam3"
	"github.com/makeworld-the-better-one/go-gemini"
	"github.com/sirupsen/logrus"
)

// ProgressListener receives human-readable status messages during long-running
// operations such as SAM tunnel building. Implement this interface in Kotlin
// and pass it to FetchDocument to display progress to the user.
// Callbacks may arrive on a background thread; dispatch to the main thread
// before updating UI state.
type ProgressListener interface {
	OnProgress(message string)
}

// Client manages a persistent SAM connection and application configuration.
// Create one instance per application lifecycle with NewClient; call Close
// when the Activity is destroyed.
type Client struct {
	mu        sync.Mutex
	dataDir   string
	cfg       *Config
	samConn   *sam3.SAM
	samStream *sam3.StreamSession
}

// NewClient creates a Client and loads (or initialises) its configuration from
// dataDir. On Android pass context.getFilesDir().getAbsolutePath().
func NewClient(dataDir string) *Client {
	logrus.SetLevel(logrus.InfoLevel)
	return &Client{
		dataDir: dataDir,
		cfg:     loadConfig(dataDir),
	}
}

// GetSAMAddr returns the configured SAM bridge address (host:port).
func (c *Client) GetSAMAddr() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cfg.SAMAddr
}

// SetSAMAddr updates the SAM bridge address and saves config. The existing
// session (if any) is closed so the next fetch reconnects to the new address.
func (c *Client) SetSAMAddr(addr string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.cfg.SAMAddr = addr
	_ = saveConfig(c.cfg, c.dataDir)
	c.resetSessionLocked()
}

// GetFontSize returns the persisted font size in sp. Defaults to 16.0 if unset.
func (c *Client) GetFontSize() float64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.cfg.FontSize <= 0 {
		return DefaultFontSize
	}
	return c.cfg.FontSize
}

// SetFontSize persists the font size in sp. Values outside [8, 48] are ignored.
func (c *Client) SetFontSize(size float64) {
	if size < 8 || size > 48 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.cfg.FontSize = size
	_ = saveConfig(c.cfg, c.dataDir)
}

// ClearTOFUPin removes the pinned certificate fingerprint for host, allowing
// the next connection to that host to accept whatever certificate it presents.
func (c *Client) ClearTOFUPin(host string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.cfg.TOFUPins != nil {
		delete(c.cfg.TOFUPins, host)
		_ = saveConfig(c.cfg, c.dataDir)
	}
}

// Close shuts down the SAM session. Call from Activity.onDestroy().
func (c *Client) Close() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.resetSessionLocked()
}

// resetSessionLocked closes the active SAM session. Caller must hold c.mu.
func (c *Client) resetSessionLocked() {
	if c.samStream != nil {
		c.samStream.Close()
		c.samStream = nil
	}
	if c.samConn != nil {
		c.samConn.Close()
		c.samConn = nil
	}
}

// ensureSession lazily creates and caches the SAM connection and stream session.
// Subsequent calls return immediately if the session is already live.
func (c *Client) ensureSession(listener ProgressListener) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.samStream != nil {
		return nil
	}

	progress(listener, "Connecting to local I2P router...")
	logrus.Debugf("Connecting to SAM bridge at %s", c.cfg.SAMAddr)

	sam, err := sam3.NewSAM(c.cfg.SAMAddr)
	if err != nil {
		return fmt.Errorf("failed to connect to I2P SAM bridge at %s: %w", c.cfg.SAMAddr, err)
	}
	// Fix for sam3 bug: explicitly set host/port so AcceptI2P uses the right router.
	sam.Config.SamHost, sam.Config.SamPort, _ = net.SplitHostPort(c.cfg.SAMAddr)
	logrus.Infof("Connected to I2P SAM bridge at %s", c.cfg.SAMAddr)

	progress(listener, "Loading persistent I2P destination...")
	var keys i2pkeys.I2PKeys
	if c.cfg.ClientI2PKeys == "" {
		logrus.Debug("Generating new persistent I2P client keys...")
		keys, err = sam.NewKeys("SIGNATURE_TYPE=EdDSA_SHA512_Ed25519")
		if err != nil {
			sam.Close()
			return fmt.Errorf("failed to generate I2P keys: %w", err)
		}
		var buf bytes.Buffer
		if err := i2pkeys.StoreKeysIncompat(keys, &buf); err != nil {
			sam.Close()
			return fmt.Errorf("failed to serialize I2P keys: %w", err)
		}
		c.cfg.ClientI2PKeys = buf.String()
		_ = saveConfig(c.cfg, c.dataDir)
	} else {
		logrus.Debug("Loading existing I2P client keys...")
		keys, err = i2pkeys.LoadKeysIncompat(strings.NewReader(c.cfg.ClientI2PKeys))
		if err != nil {
			sam.Close()
			return fmt.Errorf("failed to parse saved I2P keys: %w", err)
		}
	}
	logrus.Debugf("Client I2P destination: %s.b32.i2p", keys.Addr().Base32())

	progress(listener, "Building I2P tunnels (this can take several minutes)...")
	sessionID := fmt.Sprintf("mipzda-client-%d", time.Now().UnixNano())
	stream, err := sam.NewStreamSession(sessionID, keys, sam3.Options_Default)
	if err != nil {
		sam.Close()
		return fmt.Errorf("failed to create I2P stream session: %w", err)
	}
	logrus.Info("I2P stream session created successfully.")

	c.samConn = sam
	c.samStream = stream
	return nil
}

// checkTOFU implements Trust On First Use certificate pinning.
// On first connection to a host the fingerprint is stored; subsequent
// connections must match it.
func (c *Client) checkTOFU(host string, cert *x509.Certificate) error {
	fingerprint := sha256.Sum256(cert.Raw)
	fpHex := hex.EncodeToString(fingerprint[:])

	c.mu.Lock()
	defer c.mu.Unlock()

	if c.cfg.TOFUPins == nil {
		c.cfg.TOFUPins = make(map[string]string)
	}
	stored := c.cfg.TOFUPins[host]
	if stored == "" {
		c.cfg.TOFUPins[host] = fpHex
		_ = saveConfig(c.cfg, c.dataDir)
		logrus.Infof("TOFU: Trusting new certificate for %s (fingerprint: %s...)", host, fpHex[:16])
		return nil
	}
	if stored != fpHex {
		return fmt.Errorf(
			"certificate mismatch for %s\nPinned:   %s...\nReceived: %s...\n\nThe server's identity has changed. Clear the saved fingerprint via Settings.",
			host, stored[:16], fpHex[:16],
		)
	}
	return nil
}

// FetchDocument fetches and parses a Gemini document over I2P SAM.
// It blocks until the document is received or an error occurs; call it from a
// background goroutine / Kotlin coroutine on Dispatchers.IO.
// listener may be nil.
func (c *Client) FetchDocument(url string, listener ProgressListener) (*Document, error) {
	logrus.Debugf("FetchDocument: %s", url)

	if !strings.HasPrefix(url, "gemini://") {
		return nil, fmt.Errorf("invalid URL: scheme 'gemini://' is required")
	}

	parsed, err := neturl.Parse(url)
	if err != nil {
		return nil, fmt.Errorf("invalid URL: %w", err)
	}
	host := parsed.Hostname()

	if err := c.ensureSession(listener); err != nil {
		return nil, err
	}

	// Snapshot the stream reference so the Proxy closure has a stable copy
	// even if another goroutine resets the session.
	c.mu.Lock()
	stream := c.samStream
	c.mu.Unlock()

	progress(listener, "I2P session ready. Dialing destination...")

	// Ensure TLS identity exists (generated once and persisted).
	c.mu.Lock()
	if c.cfg.ClientTLSCert == "" || c.cfg.ClientTLSKey == "" {
		c.mu.Unlock()
		logrus.Debug("Generating new persistent TLS identity...")
		certPEM, keyPEM, err := generateSelfSignedCert()
		if err != nil {
			return nil, fmt.Errorf("failed to generate TLS identity: %w", err)
		}
		c.mu.Lock()
		c.cfg.ClientTLSCert = string(certPEM)
		c.cfg.ClientTLSKey = string(keyPEM)
		_ = saveConfig(c.cfg, c.dataDir)
		c.mu.Unlock()
	} else {
		c.mu.Unlock()
	}

	c.mu.Lock()
	tlsCert := c.cfg.ClientTLSCert
	tlsKey := c.cfg.ClientTLSKey
	c.mu.Unlock()

	client := &gemini.Client{
		// NoHostnameCheck: b32.i2p addresses are not valid TLS SNI hostnames.
		// NoTimeCheck: self-signed certs on hidden services often have unusual
		// validity windows. TOFU provides the identity guarantee instead.
		NoHostnameCheck: true,
		NoTimeCheck:     true,
		Proxy: func(dialer *net.Dialer, addr string) (net.Conn, error) {
			dialHost, _, err := net.SplitHostPort(addr)
			if err != nil {
				dialHost = addr
			}
			progress(listener, fmt.Sprintf("Building garlic path to %s...", dialHost))
			conn, err := stream.DialI2P(i2pkeys.I2PAddr(dialHost))
			if err != nil {
				logrus.Errorf("DialI2P failed for %s: %v", dialHost, err)
				// The session is broken; nil it so the next fetch reconnects.
				c.mu.Lock()
				if c.samStream == stream {
					c.resetSessionLocked()
				}
				c.mu.Unlock()
				return nil, err
			}
			logrus.Infof("I2P stream established to %s", dialHost)
			progress(listener, "Stream established. Performing TLS handshake...")
			return conn, nil
		},
	}

	resp, err := client.FetchWithCert(url, []byte(tlsCert), []byte(tlsKey))
	if err != nil {
		now := time.Now().Format("15:04:05")
		logrus.Errorf("[%s] Gemini fetch failed: %v", now, err)
		if strings.Contains(err.Error(), "CANT_REACH_PEER") || strings.Contains(err.Error(), "Can not reach peer") {
			return nil, fmt.Errorf("[%s] Can not reach peer over I2P. If you just started i2pd, tunnels may take 5–15 minutes to build. Please try again shortly.", now)
		}
		return nil, fmt.Errorf("[%s] failed to fetch Gemini over I2P: %w", now, err)
	}
	defer resp.Body.Close()
	logrus.Infof("Gemini fetch succeeded with status %d", resp.Status)

	if resp.Cert != nil {
		if err := c.checkTOFU(host, resp.Cert); err != nil {
			return nil, err
		}
	}

	progress(listener, "Headers received. Downloading content...")

	if resp.Status != 20 {
		return nil, fmt.Errorf("server returned error status: %d %s", resp.Status, resp.Meta)
	}

	var body bytes.Buffer
	if _, err := body.ReadFrom(resp.Body); err != nil {
		return nil, fmt.Errorf("failed to read response body: %w", err)
	}

	progress(listener, "Parsing document...")
	return parseGemtext(body.String()), nil
}

// progress emits a status message to the listener (if non-nil) and logs it.
func progress(l ProgressListener, msg string) {
	logrus.Info("Status: " + msg)
	if l != nil {
		l.OnProgress(msg)
	}
}
