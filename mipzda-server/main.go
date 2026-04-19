package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"flag"
	"fmt"
	"log"
	"mime"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"

	"git.sr.ht/~adnano/go-gemini"
	"github.com/go-i2p/i2pkeys"
	"github.com/go-i2p/sam3"
	"gopkg.in/yaml.v3"
)

type Config struct {
	SamAddr    string `yaml:"sam_addr"`
	TunnelName string `yaml:"tunnel_name"`
	StaticDir  string `yaml:"static_dir"`
	I2PKeys    string `yaml:"i2p_keys"`
	TLSCert    string `yaml:"tls_cert"`
	TLSKey     string `yaml:"tls_key"`
}

func init() {
	// Ensure the system knows about gemtext extensions
	mime.AddExtensionType(".gmi", "text/gemini")
	mime.AddExtensionType(".gemini", "text/gemini")
}

func main() {
	configPath := flag.String("config", "mipzda-server.yaml", "Path to the configuration file")
	flag.Parse()

	var cfg Config

	// 1. Read existing config if present
	if data, err := os.ReadFile(*configPath); err == nil {
		if err := yaml.Unmarshal(data, &cfg); err != nil {
			log.Fatalf("Failed to parse config file: %v", err)
		}
		log.Printf("Loaded configuration from %s", *configPath)
	}

	if cfg.SamAddr == "" {
		cfg.SamAddr = "192.168.1.11:7656"
	}
	if cfg.TunnelName == "" {
		cfg.TunnelName = "mipzda-server"
	}
	if cfg.StaticDir == "" {
		cfg.StaticDir = "tmp"
	}

	needsSave := false

	// 2. Generate TLS Certs if missing
	if cfg.TLSCert == "" || cfg.TLSKey == "" {
		log.Printf("No TLS certificate found in config, generating new self-signed cert...")
		certPEM, keyPEM, err := GenerateSelfSignedCert()
		if err != nil {
			log.Fatalf("Failed to generate TLS cert: %v", err)
		}
		cfg.TLSCert = string(certPEM)
		cfg.TLSKey = string(keyPEM)
		needsSave = true
	}

	cert, err := tls.X509KeyPair([]byte(cfg.TLSCert), []byte(cfg.TLSKey))
	if err != nil {
		log.Fatalf("Failed to load TLS keys: %v", err)
	}

	// 3. Connect to I2P SAM
	sam, err := sam3.NewSAM(cfg.SamAddr)
	if err != nil {
		log.Fatalf("Failed to connect to I2P SAM at %s: %v (Is I2P running?)", cfg.SamAddr, err)
	}
	defer sam.Close()

	// FIX for sam3 bug: Explicitly update the internal config so AcceptI2P 
	// connects to the right router instead of defaulting to 127.0.0.1.
	samHost, samPort, _ := net.SplitHostPort(cfg.SamAddr)
	sam.Config.SamHost = samHost
	sam.Config.SamPort = samPort

	// 4. Generate/Load I2P Keys
	var keys i2pkeys.I2PKeys
	if cfg.I2PKeys == "" {
		log.Printf("No I2P keys found in config, generating new EdDSA keys...")
		keys, err = sam.NewKeys("SIGNATURE_TYPE=EdDSA_SHA512_Ed25519")
		if err != nil {
			log.Fatalf("Failed to generate I2P keys: %v", err)
		}
		var buf bytes.Buffer
		if err := i2pkeys.StoreKeysIncompat(keys, &buf); err != nil {
			log.Fatalf("Failed to serialize I2P keys: %v", err)
		}
		cfg.I2PKeys = buf.String()
		needsSave = true
	} else {
		keys, err = i2pkeys.LoadKeysIncompat(strings.NewReader(cfg.I2PKeys))
		if err != nil {
			log.Fatalf("Failed to parse I2P keys from config: %v", err)
		}
	}

	// 5. Save config if it was updated
	if needsSave {
		data, err := yaml.Marshal(&cfg)
		if err != nil {
			log.Fatalf("Failed to marshal config: %v", err)
		}
		if err := os.WriteFile(*configPath, data, 0600); err != nil {
			log.Fatalf("Failed to write config file to %s: %v", *configPath, err)
		}
		log.Printf("Saved updated configuration to %s", *configPath)
	}

	dest := keys.Addr().Base32()
	// Ensure it has exactly one .b32.i2p suffix
	if !strings.HasSuffix(dest, ".b32.i2p") {
		dest += ".b32.i2p"
	}
	fmt.Printf("Mipzda I2P Gemini Server starting!\n")
	fmt.Printf("I2P Destination: %s\n", dest)
	fmt.Printf("Wait 2-5 minutes for I2P tunnels to build...\n")

	stream, err := sam.NewStreamSession(cfg.TunnelName, keys, sam3.Options_Default)
	if err != nil {
		log.Fatalf("Failed to create I2P stream session: %v", err)
	}
	defer stream.Close()

	listener, err := stream.Listen()
	if err != nil {
		log.Fatalf("Failed to listen on I2P: %v", err)
	}
	defer listener.Close()

	// 2.5 Wrap the listener to recover from SAM's AcceptI2P panic
	safeListener := &SafeListener{listener}

	// 3. Define Gemini Handler
	handler := gemini.HandlerFunc(func(ctx context.Context, w gemini.ResponseWriter, r *gemini.Request) {
		log.Printf("Request: %s", r.URL.Path)

		// Basic security: clean the path
		path := filepath.Clean(r.URL.Path)
		if path == "/" || path == "." {
			path = "/index.gmi"
		}

		fullPath := filepath.Join(cfg.StaticDir, path)

		// Check if file exists
		info, err := os.Stat(fullPath)
		if err != nil || info.IsDir() {
			w.WriteHeader(gemini.StatusNotFound, "File not found")
			return
		}

		content, err := os.ReadFile(fullPath)
		if err != nil {
			w.WriteHeader(gemini.StatusPermanentFailure, "Internal server error")
			return
		}

		// Determine the correct MIME type
		ext := filepath.Ext(fullPath)
		mimeType := mime.TypeByExtension(ext)
		if mimeType == "" {
			// Fallback if the extension isn't mapped
			mimeType = "application/octet-stream"
		}

		// Set the media type in the Gemini response header (defaults to text/gemini if unset)
		w.SetMediaType(mimeType)
		w.Write(content)
	})

	// 4. Setup Gemini Server
	// Note: TLS is handled below by wrapping the I2P listener with tls.NewListener.
	// gemini.Server.GetCertificate is only used by ListenAndServe (which creates its
	// own TLS listener); since we call Serve directly with a pre-wrapped TLS listener,
	// that field is not set here.
	srv := &gemini.Server{
		Handler: handler,
	}

	// 5. Wrap I2P Listener with TLS (Gemini requires TLS)
	// Even though I2P is encrypted, the protocol handshake is mandatory.
	tlsConfig := &tls.Config{
		Certificates: []tls.Certificate{cert},
		MinVersion:   tls.VersionTLS12,
		ClientAuth:   tls.RequestClientCert,
	}
	tlsListener := tls.NewListener(safeListener, tlsConfig)

	log.Printf("Listening for Gemini requests over I2P...")
	if err := srv.Serve(context.Background(), tlsListener); err != nil {
		log.Fatalf("Server error: %v", err)
	}
}
// SafeListener wraps a net.Listener and recovers from panics in its Accept method.
// This is necessary to work around a known bug in go-i2p/sam3 where AcceptI2P panics
// if it fails to open a new socket to the SAM bridge.
type SafeListener struct {
	net.Listener
}

func (sl *SafeListener) Accept() (net.Conn, error) {
	for {
		var conn net.Conn
		var err error
		panicked := true
		func() {
			defer func() {
				if r := recover(); r != nil {
					log.Printf("Recovered from panic in Accept: %v", r)
					// The sam3 AcceptI2P failed and panicked, meaning this connection
					// was lost. We should sleep briefly to avoid spin-looping
					// if SAM is down, and then try accepting the *next* connection.
				}
			}()
			conn, err = sl.Listener.Accept()
			panicked = false
		}()

		if panicked {
			time.Sleep(200 * time.Millisecond)
			continue
		}

		return conn, err
	}
}
