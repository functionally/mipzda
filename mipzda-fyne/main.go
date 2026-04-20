package main

import (
	_ "embed"

	"bytes"
	"context"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"fmt"
	"io"
	"net"
	neturl "net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/app"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
	"github.com/go-i2p/go-i2p/lib/config"
	"github.com/go-i2p/go-sam-bridge/lib/embedding"
	"github.com/go-i2p/i2pkeys"
	i2plogger "github.com/go-i2p/logger"
	"github.com/go-i2p/sam3"
	"github.com/makeworld-the-better-one/go-gemini"
	gemtext "github.com/mcecode/gemtext-parser"
	"github.com/sirupsen/logrus"
)

const DefaultSamAddr = "127.0.0.1:7656"
const DefaultFontSize float64 = 14.0

// bundledNetDb is a snapshot of I2P RouterInfo files fetched from a live router.
// It is used as a fallback seed when no external I2P router is available and the
// embedded router's own saved NetDB is empty or stale.
//
//go:embed netDb.zip
var bundledNetDb []byte

// Package-level state for the active SAM session. The session is created lazily
// on the first fetch and reused for all subsequent navigations.
var (
	activeSamAddr string
	currentURL    string
	samConn       *sam3.SAM
	samStream     *sam3.StreamSession
	samMu         sync.Mutex
)

type customTheme struct {
	fyne.Theme
	fontSize float32
}

func (c *customTheme) Size(name fyne.ThemeSizeName) float32 {
	if name == theme.SizeNameText {
		return c.fontSize
	}
	return theme.DefaultTheme().Size(name)
}

func checkPort(addr string) bool {
	conn, err := net.DialTimeout("tcp", addr, 1*time.Second)
	if err != nil {
		return false
	}
	conn.Close()
	return true
}

// ensureSession lazily creates and caches a SAM connection and stream session.
// Subsequent calls return immediately if the session is already established.
// If the dial-time proxy detects a broken session, it nils samStream/samConn
// so the next call here recreates them.
func ensureSession(myApp fyne.App, updateProgress func(string)) error {
	samMu.Lock()
	defer samMu.Unlock()

	if samStream != nil {
		return nil
	}

	updateProgress("Connecting to local I2P router...")
	logrus.Debugf("Connecting to SAM bridge at %s", activeSamAddr)
	sam, err := sam3.NewSAM(activeSamAddr)
	if err != nil {
		logrus.Errorf("Failed to connect to SAM bridge at %s: %v", activeSamAddr, err)
		return fmt.Errorf("failed to connect to I2P SAM bridge at %s: %w", activeSamAddr, err)
	}
	// Fix for sam3 bug: explicitly set the host/port so AcceptI2P connects
	// to the right router instead of defaulting to 127.0.0.1.
	sam.Config.SamHost, sam.Config.SamPort, _ = net.SplitHostPort(activeSamAddr)
	logrus.Infof("Connected to I2P SAM bridge at %s", activeSamAddr)

	updateProgress("Loading persistent I2P destination...")
	var keys i2pkeys.I2PKeys
	i2pKeysStr := myApp.Preferences().String("clientI2PKeys")
	if i2pKeysStr == "" {
		logrus.Debug("Generating new persistent I2P client keys...")
		keys, err = sam.NewKeys("SIGNATURE_TYPE=EdDSA_SHA512_Ed25519")
		if err != nil {
			sam.Close()
			logrus.Errorf("Failed to generate I2P keys: %v", err)
			return fmt.Errorf("failed to generate I2P keys: %w", err)
		}
		var buf bytes.Buffer
		if err := i2pkeys.StoreKeysIncompat(keys, &buf); err != nil {
			sam.Close()
			return fmt.Errorf("failed to serialize I2P keys: %w", err)
		}
		myApp.Preferences().SetString("clientI2PKeys", buf.String())
	} else {
		logrus.Debug("Loading existing I2P client keys...")
		keys, err = i2pkeys.LoadKeysIncompat(strings.NewReader(i2pKeysStr))
		if err != nil {
			sam.Close()
			return fmt.Errorf("failed to parse saved I2P keys: %w", err)
		}
	}
	logrus.Debugf("Client I2P destination: %s.b32.i2p", keys.Addr().Base32())

	updateProgress("Building I2P tunnels (this can take several minutes)...")
	logrus.Debug("Creating I2P stream session...")
	sessionID := fmt.Sprintf("mipzda-client-%d", time.Now().UnixNano())
	stream, err := sam.NewStreamSession(sessionID, keys, sam3.Options_Default)
	if err != nil {
		sam.Close()
		logrus.Errorf("Failed to create I2P stream session: %v", err)
		return fmt.Errorf("failed to create I2P stream session: %w", err)
	}
	logrus.Info("I2P stream session created successfully.")

	samConn = sam
	samStream = stream
	return nil
}

// checkTOFU implements Trust On First Use certificate pinning for Gemini over I2P.
// On first connection to a host the certificate's SHA-256 fingerprint is stored
// in app preferences. Subsequent connections must present the same fingerprint.
func checkTOFU(myApp fyne.App, host string, cert *x509.Certificate) error {
	fingerprint := sha256.Sum256(cert.Raw)
	fpHex := hex.EncodeToString(fingerprint[:])

	key := "tofu_" + host
	stored := myApp.Preferences().String(key)
	if stored == "" {
		myApp.Preferences().SetString(key, fpHex)
		logrus.Infof("TOFU: Trusting new certificate for %s (fingerprint: %s...)", host, fpHex[:16])
		return nil
	}
	if stored != fpHex {
		return fmt.Errorf(
			"certificate mismatch for %s\nPinned:   %s...\nReceived: %s...\n\nThe server's identity has changed. If you trust this change, clear the saved fingerprint via Settings.",
			host, stored[:16], fpHex[:16],
		)
	}
	return nil
}

func fetchDocument(myApp fyne.App, url string, updateProgress func(string)) (Document, error) {
	logrus.Debugf("fetchDocument called for URL: %s", url)

	if !strings.HasPrefix(url, "gemini://") {
		return Document{}, fmt.Errorf("invalid URL: scheme 'gemini://' is required")
	}

	// Parse the host now for TOFU, before the fetch.
	parsed, err := neturl.Parse(url)
	if err != nil {
		return Document{}, fmt.Errorf("invalid URL: %w", err)
	}
	host := parsed.Hostname()

	if err := ensureSession(myApp, updateProgress); err != nil {
		return Document{}, err
	}

	// Snapshot the stream under the lock so the proxy closure below has a
	// stable reference even if another goroutine resets the session.
	samMu.Lock()
	stream := samStream
	samMu.Unlock()

	updateProgress("I2P session ready. Dialing destination...")

	// Load persistent TLS identity for Gemini client certificate authentication.
	tlsCertStr := myApp.Preferences().String("clientTLSCert")
	tlsKeyStr := myApp.Preferences().String("clientTLSKey")

	client := &gemini.Client{
		// NoHostnameCheck: b32.i2p addresses are not valid TLS SNI hostnames.
		// NoTimeCheck: self-signed certs on hidden services often have wide or
		// unusual validity windows. TOFU (below) provides the identity guarantee.
		NoHostnameCheck: true,
		NoTimeCheck:     true,
		Proxy: func(dialer *net.Dialer, addr string) (net.Conn, error) {
			dialHost, _, err := net.SplitHostPort(addr)
			if err != nil {
				dialHost = addr
			}
			logrus.Debugf("Dialing I2P address: %s", dialHost)
			updateProgress(fmt.Sprintf("Building garlic path to %s...", dialHost))
			conn, err := stream.DialI2P(i2pkeys.I2PAddr(dialHost))
			if err != nil {
				logrus.Errorf("DialI2P failed for %s: %v", dialHost, err)
				// The session appears broken; nil it out so the next fetch recreates it.
				samMu.Lock()
				if samStream == stream {
					samStream.Close()
					samStream = nil
					samConn.Close()
					samConn = nil
				}
				samMu.Unlock()
				return nil, err
			}
			logrus.Infof("I2P stream established to %s", dialHost)
			updateProgress("Stream established. Performing TLS handshake...")
			return conn, nil
		},
	}

	logrus.Debugf("Fetching %s...", url)
	resp, err := client.FetchWithCert(url, []byte(tlsCertStr), []byte(tlsKeyStr))
	if err != nil {
		now := time.Now().Format("15:04:05")
		logrus.Errorf("[%s] Gemini fetch failed: %v", now, err)
		if strings.Contains(err.Error(), "CANT_REACH_PEER") || strings.Contains(err.Error(), "Can not reach peer") {
			return Document{}, fmt.Errorf("[%s] Can not reach peer over I2P.\n\nIf you just started the embedded router, it may take 5–15 minutes for the I2P network to build tunnels and populate the network database. Please try again shortly.", now)
		}
		return Document{}, fmt.Errorf("[%s] failed to fetch Gemini over I2P: %w", now, err)
	}
	defer resp.Body.Close()
	logrus.Infof("Gemini fetch succeeded with status %d", resp.Status)

	// TOFU: verify the server certificate matches our pinned fingerprint.
	if resp.Cert != nil {
		if err := checkTOFU(myApp, host, resp.Cert); err != nil {
			return Document{}, err
		}
	}

	updateProgress("Headers received. Downloading content...")

	if resp.Status != 20 {
		return Document{}, fmt.Errorf("server returned error status: %d %s", resp.Status, resp.Meta)
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		logrus.Errorf("Failed to read response body: %v", err)
		return Document{}, fmt.Errorf("failed to read response body: %w", err)
	}

	logrus.Debug("Parsing Gemtext response...")
	updateProgress("Parsing document...")
	return ParseGemtext(string(body)), nil
}

type TagNode struct {
	Name     string
	Path     string
	Children []*TagNode
	DocIDs   []int
}

func buildTagTree(docs []Document) *TagNode {
	root := &TagNode{Name: "Tags", Path: ""}

	for _, doc := range docs {
		for _, fullTag := range doc.Tags {
			parts := strings.Split(fullTag, "/")
			current := root
			path := ""
			for _, part := range parts {
				if path == "" {
					path = part
				} else {
					path = path + "/" + part
				}

				var found *TagNode
				for _, child := range current.Children {
					if child.Name == part {
						found = child
						break
					}
				}

				if found == nil {
					found = &TagNode{Name: part, Path: path}
					current.Children = append(current.Children, found)
				}
				current = found
			}
			current.DocIDs = append(current.DocIDs, doc.ID)
		}
	}

	sortTree(root)
	return root
}

func sortTree(node *TagNode) {
	sort.Slice(node.Children, func(i, j int) bool {
		return node.Children[i].Name < node.Children[j].Name
	})
	for _, child := range node.Children {
		sortTree(child)
	}
}

func main() {
	myApp := app.NewWithID("io.i2p.portal")

	// 1. Configure all loggers to use the global standard logger at Info level
	logrus.SetLevel(logrus.InfoLevel)
	logrus.SetOutput(os.Stdout)

	// Ensure the internal Go-I2P logger also uses this configuration
	i2plog := i2plogger.GetGoI2PLogger()
	i2plog.Logger = logrus.StandardLogger()

	logger := logrus.StandardLogger()
	logger.Info("Starting Mipzda. Initializing I2P configuration...")

	// Load settings
	if !myApp.Preferences().Bool("settings_initialized") {
		// Populate all default keys in the configuration file on first launch
		myApp.Preferences().SetString("samAddr", DefaultSamAddr)
		myApp.Preferences().SetFloat("fontSize", DefaultFontSize)
		myApp.Preferences().SetBool("settings_initialized", true)
	}

	// Always ensure TLS cert exists (generate if missing)
	tlsCertStr := myApp.Preferences().String("clientTLSCert")
	tlsKeyStr := myApp.Preferences().String("clientTLSKey")
	if tlsCertStr == "" || tlsKeyStr == "" {
		logger.Debug("Generating new persistent TLS identity...")
		certPEM, keyPEM, err := GenerateSelfSignedCert()
		if err != nil {
			logger.Fatalf("Failed to generate TLS identity: %v", err)
		}
		myApp.Preferences().SetString("clientTLSCert", string(certPEM))
		myApp.Preferences().SetString("clientTLSKey", string(keyPEM))
	}

	activeSamAddr = myApp.Preferences().StringWithFallback("samAddr", DefaultSamAddr)
	fontSize := myApp.Preferences().FloatWithFallback("fontSize", DefaultFontSize)
	myApp.Settings().SetTheme(&customTheme{Theme: theme.DefaultTheme(), fontSize: float32(fontSize)})

	var tcpListener net.Listener
	var bridge *embedding.Bridge

	if checkPort(activeSamAddr) {
		logger.Infof("Found running I2P router at %s. Skipping embedded router.", activeSamAddr)
	} else {
		logger.Infof("No running I2P router found at %s. Starting embedded router...", activeSamAddr)

		// Configure the bootstrap strategy before starting the bridge:
		//
		// 1. Bundled reseed zip (Fix B): extracted once to ~/.go-i2p/netDb.zip so the
		//    file bootstrap can seed the router without any internet access.
		//
		// 2. Persist the NetDB: add the embedded router's own netDb directory to the
		//    local search paths so that after a successful run the cached RouterInfos
		//    are re-used on the next start (avoiding a full reseed each time).
		//
		// 3. Keep the remote reseed list as a last-resort fallback with working servers
		//    (the default only includes reseed.i2pgit.org which currently returns 404).
		homeDir, err := os.UserHomeDir()
		if err != nil {
			logger.Fatalf("Failed to determine home directory: %v", err)
		}
		goI2PDir := filepath.Join(homeDir, ".go-i2p")
		if err := os.MkdirAll(goI2PDir, 0755); err != nil {
			logger.Fatalf("Failed to create go-i2p data directory: %v", err)
		}

		// Extract the bundled seed zip once; never overwrite a file the user may
		// have replaced with a fresher snapshot.
		netDbZipPath := filepath.Join(goI2PDir, "netDb.zip")
		if _, err := os.Stat(netDbZipPath); os.IsNotExist(err) {
			logger.Infof("Extracting bundled NetDB seed to %s...", netDbZipPath)
			if err := os.WriteFile(netDbZipPath, bundledNetDb, 0644); err != nil {
				logger.Warnf("Failed to write bundled NetDB seed: %v — remote reseed will be used instead", err)
			}
		}
		config.DefaultBootstrapConfig.ReseedFilePath = netDbZipPath

		// Teach the local-netDb bootstrap where the embedded router saves its own
		// RouterInfo cache, so subsequent starts can reuse it without re-seeding.
		savedNetDbPath := filepath.Join(goI2PDir, "config", "netDb")
		config.DefaultBootstrapConfig.LocalNetDbPaths = []string{savedNetDbPath}

		config.DefaultBootstrapConfig.ReseedServers = []*config.ReseedConfig{
			{
				Url:            "https://reseed.i2p-projekt.de/",
				SU3Fingerprint: "zittymac_at_gmail.com.crt",
			},
			{
				Url:            "https://reseed.rubenwardy.com/",
				SU3Fingerprint: "rubenwardy_at_gmail.com.crt",
			},
			{
				Url:            "https://reseed.i2pd.xyz/",
				SU3Fingerprint: "hottuna_at_me.com.crt",
			},
		}

		tcpListener, err = net.Listen("tcp", activeSamAddr)
		if err != nil {
			logger.Fatalf("Failed to bind local port for embedded router at %s: %v", activeSamAddr, err)
		}

		bridge, err = embedding.New(
			embedding.WithListenAddr(activeSamAddr),
			embedding.WithListener(tcpListener),
			embedding.WithLogger(logger),
		)
		if err != nil {
			logger.Fatalf("Failed to initialize embedded I2P router: %v", err)
		}

		if err := bridge.Start(context.Background()); err != nil {
			logger.Fatalf("Embedded SAM bridge failed to start: %v", err)
		}
		logger.Info("Embedded I2P Router and SAM bridge started successfully")

		go func() {
			for {
				time.Sleep(1 * time.Second)
				if !bridge.Running() {
					logger.Fatalf("CRITICAL ERROR: Embedded SAM bridge stopped unexpectedly in the background!")
				}
			}
		}()
	}

	myWindow := myApp.NewWindow("Mipzda - I2P Gemini Portal")
	myWindow.Resize(fyne.NewSize(800, 600))

	docs := getHardcodedDocuments()
	tagRoot := buildTagTree(docs)

	// UI Components
	docView := container.NewVBox()
	docScroll := container.NewVScroll(docView)

	docList := widget.NewList(
		func() int { return 0 },
		func() fyne.CanvasObject { return widget.NewLabel("") },
		func(id widget.ListItemID, obj fyne.CanvasObject) {},
	)

	var filteredDocs []Document
	var currentTagPath string

	updateDocList := func(tagPath string) {
		currentTagPath = tagPath
		filteredDocs = nil
		seen := make(map[int]bool)

		var findDocs func(n *TagNode)
		findDocs = func(n *TagNode) {
			for _, id := range n.DocIDs {
				if !seen[id] {
					filteredDocs = append(filteredDocs, docs[id])
					seen[id] = true
				}
			}
			for _, child := range n.Children {
				findDocs(child)
			}
		}

		current := tagRoot
		if tagPath != "" {
			parts := strings.Split(tagPath, "/")
			for _, part := range parts {
				var found *TagNode
				for _, child := range current.Children {
					if child.Name == part {
						found = child
						break
					}
				}
				if found != nil {
					current = found
				} else {
					break
				}
			}
		}

		findDocs(current)

		docList.Length = func() int { return len(filteredDocs) }
		docList.UpdateItem = func(id widget.ListItemID, obj fyne.CanvasObject) {
			doc := filteredDocs[id]
			obj.(*widget.Label).SetText(doc.Title)
		}
		docList.Refresh()
	}

	// navigateTo is the single entry point for all navigation: the Go button,
	// link clicks, and any future back/forward controls all funnel through here.
	// It is declared as a var so renderDocument can capture it for link buttons.
	var navigateTo func(rawURL string)

	docList.OnSelected = func(id widget.ListItemID) {
		renderDocument(filteredDocs[id], docView, navigateTo)
	}

	tree := widget.NewTree(
		func(id string) []string {
			node := findNode(tagRoot, id)
			if node == nil {
				return nil
			}
			var children []string
			for _, c := range node.Children {
				children = append(children, c.Path)
			}
			return children
		},
		func(id string) bool {
			node := findNode(tagRoot, id)
			return node != nil && len(node.Children) > 0
		},
		func(branch bool) fyne.CanvasObject {
			return widget.NewLabel("")
		},
		func(id string, branch bool, obj fyne.CanvasObject) {
			node := findNode(tagRoot, id)
			if node != nil {
				obj.(*widget.Label).SetText(node.Name)
			}
		},
	)
	tree.OnSelected = func(id string) {
		updateDocList(id)
	}

	searchEntry := widget.NewEntry()
	searchEntry.SetPlaceHolder("Search tags...")

	addressEntry := widget.NewEntry()
	addressEntry.SetPlaceHolder("Enter gemini:// address (required)...")

	// Status Bar
	statusLabel := widget.NewLabel("Ready")
	statusLabel.TextStyle = fyne.TextStyle{Italic: true}
	statusLabel.Wrapping = fyne.TextWrapWord
	statusBar := container.NewVBox(widget.NewSeparator(), statusLabel)

	goBtn := widget.NewButton("Go", func() {
		url := addressEntry.Text
		if url == "" {
			return
		}
		navigateTo(url)
	})

	navigateTo = func(rawURL string) {
		// Resolve relative URLs against the current page.
		if !strings.HasPrefix(rawURL, "gemini://") && currentURL != "" {
			base, err := neturl.Parse(currentURL)
			if err == nil {
				ref, err := neturl.Parse(rawURL)
				if err == nil {
					rawURL = base.ResolveReference(ref).String()
				}
			}
		}

		addressEntry.SetText(rawURL)
		docView.RemoveAll()
		statusLabel.SetText(fmt.Sprintf("Loading %s...", rawURL))

		progressCallback := func(msg string) {
			statusLabel.SetText(msg)
			logrus.Info("Status: " + msg)
		}

		url := rawURL // capture for the goroutine
		go func() {
			doc, err := fetchDocument(myApp, url, progressCallback)
			if err != nil {
				statusLabel.SetText("Error fetching document.")
				docView.RemoveAll()
				errLabel := widget.NewLabel(fmt.Sprintf("Error fetching document:\n%v", err))
				errLabel.TextStyle = fyne.TextStyle{Bold: true}
				errLabel.Wrapping = fyne.TextWrapWord
				docView.Add(errLabel)
				docView.Refresh()
				return
			}
			currentURL = url
			statusLabel.SetText(fmt.Sprintf("Loaded %s", url))
			renderDocument(doc, docView, navigateTo)
		}()
	}

	settingsBtn := widget.NewButtonWithIcon("", theme.SettingsIcon(), func() {
		addrEntry := widget.NewEntry()
		addrEntry.SetText(myApp.Preferences().StringWithFallback("samAddr", DefaultSamAddr))

		fontEntry := widget.NewEntry()
		fontEntry.SetText(fmt.Sprintf("%.1f", myApp.Preferences().FloatWithFallback("fontSize", DefaultFontSize)))

		items := []*widget.FormItem{
			widget.NewFormItem("SAM Bridge Address", addrEntry),
			widget.NewFormItem("Font Size", fontEntry),
		}

		d := dialog.NewForm("Settings", "Save", "Cancel", items, func(saved bool) {
			if saved {
				// Address
				newAddr := strings.TrimSpace(addrEntry.Text)
				myApp.Preferences().SetString("samAddr", newAddr)
				activeSamAddr = newAddr

				// Font
				if fs, err := strconv.ParseFloat(fontEntry.Text, 64); err == nil && fs > 5 && fs < 100 {
					myApp.Preferences().SetFloat("fontSize", fs)
					myApp.Settings().SetTheme(&customTheme{Theme: theme.DefaultTheme(), fontSize: float32(fs)})
				}

				dialog.ShowInformation("Settings Saved", "Preferences updated.\n\nRestart the app if you need the embedded router to bind to the new SAM address.", myWindow)
			}
		}, myWindow)
		d.Resize(fyne.NewSize(400, 0))
		d.Show()
	})

	// Wire up search: filter docs by title or tags containing the search text.
	searchEntry.OnChanged = func(text string) {
		if text == "" {
			updateDocList(currentTagPath)
			return
		}
		lower := strings.ToLower(text)
		filteredDocs = nil
		for _, doc := range docs {
			matched := strings.Contains(strings.ToLower(doc.Title), lower)
			if !matched {
				for _, tag := range doc.Tags {
					if strings.Contains(strings.ToLower(tag), lower) {
						matched = true
						break
					}
				}
			}
			if matched {
				filteredDocs = append(filteredDocs, doc)
			}
		}
		docList.Length = func() int { return len(filteredDocs) }
		docList.UpdateItem = func(id widget.ListItemID, obj fyne.CanvasObject) {
			obj.(*widget.Label).SetText(filteredDocs[id].Title)
		}
		docList.Refresh()
	}

	topBar := container.NewBorder(nil, nil, nil, container.NewHBox(goBtn, settingsBtn), addressEntry)
	left := container.NewBorder(searchEntry, nil, nil, nil, tree)
	splitRight := container.NewHSplit(docList, docScroll)
	splitRight.SetOffset(0.3)

	// Add statusBar to the bottom of the right pane
	right := container.NewBorder(topBar, statusBar, nil, nil, splitRight)

	split := container.NewHSplit(left, right)
	split.SetOffset(0.3)

	myWindow.SetContent(split)

	updateDocList("")
	myWindow.ShowAndRun()

	// Cleanup: stop embedded router and close persistent SAM session.
	if bridge != nil {
		logrus.Info("Stopping embedded SAM bridge...")
		if err := bridge.Stop(context.Background()); err != nil {
			logrus.WithError(err).Warn("Error stopping embedded bridge")
		}
	}
	if tcpListener != nil {
		logrus.Info("Closing embedded TCP listener.")
		tcpListener.Close()
	}
	samMu.Lock()
	if samStream != nil {
		samStream.Close()
	}
	if samConn != nil {
		samConn.Close()
	}
	samMu.Unlock()
}

func findNode(root *TagNode, path string) *TagNode {
	if path == "" {
		return root
	}
	parts := strings.Split(path, "/")
	current := root
	for _, part := range parts {
		var found *TagNode
		for _, child := range current.Children {
			if child.Name == part {
				found = child
				break
			}
		}
		if found == nil {
			return nil
		}
		current = found
	}
	return current
}

func renderDocument(doc Document, docView *fyne.Container, navigate func(string)) {
	docView.RemoveAll()

	inPreformat := false
	var preformatBuffer []string

	flushPreformat := func() {
		if len(preformatBuffer) > 0 {
			block := strings.Join(preformatBuffer, "\n")
			label := widget.NewLabel(block)
			label.TextStyle = fyne.TextStyle{Monospace: true}
			scroll := container.NewHScroll(label)
			docView.Add(scroll)
			preformatBuffer = nil
		}
	}

	for _, elem := range doc.Parsed {
		if inPreformat {
			if elem.Type() == gemtext.ElementTypes.PreformatToggle() {
				inPreformat = false
				flushPreformat()
			} else if elem.Type() == gemtext.ElementTypes.Text() {
				t := elem.(gemtext.Text)
				preformatBuffer = append(preformatBuffer, t.Text())
			} else {
				preformatBuffer = append(preformatBuffer, fmt.Sprintf("%v", elem))
			}
			continue
		}

		if elem.Type() == gemtext.ElementTypes.PreformatToggle() {
			inPreformat = true
			continue
		}

		if elem.Type() == gemtext.ElementTypes.Heading() {
			h := elem.(gemtext.Heading)
			level := widget.RichTextStyleHeading
			if h.Level() == gemtext.HeadingLevels.SubHeading() {
				level = widget.RichTextStyleSubHeading
			} else if h.Level() == gemtext.HeadingLevels.SubSubHeading() {
				level = widget.RichTextStyleStrong
			}

			rt := widget.NewRichText(&widget.TextSegment{
				Style: level,
				Text:  h.Text(),
			})
			docView.Add(rt)

		} else if elem.Type() == gemtext.ElementTypes.List() {
			l := elem.(gemtext.List)
			docView.Add(widget.NewLabel(" • " + l.Text()))

		} else if elem.Type() == gemtext.ElementTypes.Link() {
			l := elem.(gemtext.Link)
			name := l.Text()
			if name == "" {
				name = l.URL()
			}
			linkURL := l.URL()
			btn := widget.NewButton("=> "+name, func() {
				navigate(linkURL)
			})
			btn.Alignment = widget.ButtonAlignLeading
			docView.Add(btn)

		} else if elem.Type() == gemtext.ElementTypes.Quote() {
			q := elem.(gemtext.Quote)
			label := widget.NewLabel(q.Text())
			label.TextStyle = fyne.TextStyle{Italic: true}
			padded := container.New(
				layout.NewPaddedLayout(),
				label,
			)
			docView.Add(padded)

		} else if elem.Type() == gemtext.ElementTypes.Text() {
			t := elem.(gemtext.Text)
			if t.Text() == "" {
				docView.Add(widget.NewLabel(""))
			} else {
				label := widget.NewLabel(t.Text())
				label.Wrapping = fyne.TextWrapWord
				docView.Add(label)
			}
		} else {
			if t, ok := elem.(gemtext.Text); ok {
				label := widget.NewLabel(t.Text())
				label.Wrapping = fyne.TextWrapWord
				docView.Add(label)
			}
		}
	}

	if inPreformat {
		flushPreformat()
	}

	docView.Refresh()
}
