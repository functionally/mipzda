package main

import (
	"context"
	"crypto/tls"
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
)

func init() {
	// Ensure the system knows about gemtext extensions
	mime.AddExtensionType(".gmi", "text/gemini")
	mime.AddExtensionType(".gemini", "text/gemini")
}

func main() {
	// 1. Setup TLS for Gemini
	cert, err := GenerateSelfSignedCert()
	if err != nil {
		log.Fatalf("Failed to generate TLS cert: %v", err)
	}

	// 2. Connect to I2P SAM
	samAddr := "192.168.1.11:7656"
	sam, err := sam3.NewSAM(samAddr)
	if err != nil {
		log.Fatalf("Failed to connect to I2P SAM at %s: %v (Is I2P running?)", samAddr, err)
	}
	defer sam.Close()
	
	// FIX for sam3 bug: Explicitly update the internal config so AcceptI2P 
	// connects to the right router instead of defaulting to 127.0.0.1.
	// We cannot use SetSAMAddress because it hardcodes an overwrite to 127.0.0.1.
	sam.Config.SamHost = "192.168.1.11"
	sam.Config.SamPort = "7656"

	keyFile := "mipzda-server.keys"
	keys, err := i2pkeys.LoadKeys(keyFile)
	if err != nil {
		log.Printf("No existing keys found in %s, generating new transient keys...", keyFile)
		keys, err = sam.NewKeys()
		if err != nil {
			log.Fatalf("Failed to generate I2P keys: %v", err)
		}
		if err := i2pkeys.StoreKeys(keys, keyFile); err != nil {
			log.Fatalf("Failed to persist new I2P keys to %s: %v", keyFile, err)
		}
		log.Printf("Successfully saved new I2P destination keys to %s", keyFile)
	} else {
		log.Printf("Loaded existing I2P destination keys from %s", keyFile)
	}

	dest := keys.Addr().Base32()
	// Ensure it has exactly one .b32.i2p suffix
	if !strings.HasSuffix(dest, ".b32.i2p") {
		dest += ".b32.i2p"
	}
	fmt.Printf("Mipzda I2P Gemini Server starting!\n")
	fmt.Printf("I2P Destination: %s\n", dest)
	fmt.Printf("Wait 2-5 minutes for I2P tunnels to build...\n")

	stream, err := sam.NewStreamSession("mipzda-server", keys, sam3.Options_Default)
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

		fullPath := filepath.Join("tmp", path)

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
	srv := &gemini.Server{
		Handler: handler,
		GetCertificate: func(hostname string) (*tls.Certificate, error) {
			return &cert, nil
		},
	}

	// 5. Wrap I2P Listener with TLS (Gemini requires TLS)
	// Even though I2P is encrypted, the protocol handshake is mandatory.
	tlsConfig := &tls.Config{
		Certificates: []tls.Certificate{cert},
		MinVersion:   tls.VersionTLS12,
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
