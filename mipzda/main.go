package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/app"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
	"github.com/go-i2p/go-sam-bridge/lib/embedding"
	"github.com/go-i2p/i2pkeys"
	"github.com/go-i2p/sam3"
	"github.com/go-i2p/go-i2p/lib/config"
	i2plogger "github.com/go-i2p/logger"
	"github.com/makeworld-the-better-one/go-gemini"
	gemtext "github.com/mcecode/gemtext-parser"
	"github.com/sirupsen/logrus"
)

const DefaultSamAddr = "127.0.0.1:7656"
const DefaultFontSize float64 = 14.0

var activeSamAddr string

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

func fetchDocument(app fyne.App, url string, updateProgress func(string)) (Document, error) {
	logrus.Debugf("fetchDocument called for URL: %s", url)

	if !strings.HasPrefix(url, "gemini://") {
		return Document{}, fmt.Errorf("invalid URL: scheme 'gemini://' is required")
	}

	updateProgress("Connecting to local I2P router...")
	logrus.Debugf("Attempting to connect to active SAM bridge at %s", activeSamAddr)
	sam, err := sam3.NewSAM(activeSamAddr)
	if err != nil {
		logrus.Errorf("Failed to connect to active SAM bridge at %s: %v", activeSamAddr, err)
		return Document{}, fmt.Errorf("failed to connect to I2P SAM bridge at %s: %w", activeSamAddr, err)
	}
	defer sam.Close()
	logrus.Infof("Successfully connected to I2P SAM bridge at %s", activeSamAddr)

	sam.Config.SamHost, sam.Config.SamPort, _ = net.SplitHostPort(activeSamAddr)

	updateProgress("Loading persistent I2P destination...")
	
	var keys i2pkeys.I2PKeys
	i2pKeysStr := app.Preferences().String("clientI2PKeys")
	if i2pKeysStr == "" {
		logrus.Debug("Generating new persistent I2P client keys...")
		keys, err = sam.NewKeys("SIGNATURE_TYPE=EdDSA_SHA512_Ed25519")
		if err != nil {
			logrus.Errorf("Failed to generate I2P keys: %v", err)
			return Document{}, fmt.Errorf("failed to generate I2P keys: %w", err)
		}
		
		var buf bytes.Buffer
		if err := i2pkeys.StoreKeysIncompat(keys, &buf); err != nil {
			return Document{}, fmt.Errorf("failed to serialize I2P keys: %w", err)
		}
		app.Preferences().SetString("clientI2PKeys", buf.String())
	} else {
		logrus.Debug("Loading existing I2P client keys...")
		keys, err = i2pkeys.LoadKeysIncompat(strings.NewReader(i2pKeysStr))
		if err != nil {
			return Document{}, fmt.Errorf("failed to parse saved I2P keys: %w", err)
		}
	}
	logrus.Debugf("Client I2P destination is: %s.b32.i2p", keys.Addr().Base32())

	// Load persistent TLS Identity
	tlsCertStr := app.Preferences().String("clientTLSCert")
	tlsKeyStr := app.Preferences().String("clientTLSKey")

	updateProgress("Building I2P tunnels (this can take several minutes)...")
	logrus.Debug("Creating I2P stream session...")
	sessionID := fmt.Sprintf("mipzda-client-%d", time.Now().UnixNano())
	stream, err := sam.NewStreamSession(sessionID, keys, sam3.Options_Default)
	if err != nil {
		logrus.Errorf("Failed to create I2P stream session: %v", err)
		return Document{}, fmt.Errorf("failed to create I2P stream session: %w", err)
	}
	defer stream.Close()
	logrus.Info("I2P stream session created successfully.")
	updateProgress("I2P session ready. Dialing destination...")

	client := &gemini.Client{
		Proxy: func(dialer *net.Dialer, addr string) (net.Conn, error) {
			logrus.Debugf("Gemini client Proxy dialing address: %s", addr)
			host, _, err := net.SplitHostPort(addr)
			if err != nil {
				host = addr
			}
			logrus.Debugf("Extracted I2P host: %s", host)
			updateProgress(fmt.Sprintf("Building garlic path to %s...", host))
			conn, err := stream.DialI2P(i2pkeys.I2PAddr(host))
			if err != nil {
				logrus.Errorf("stream.DialI2P failed for %s: %v (Check if tunnels are ready)", host, err)
			} else {
				logrus.Infof("Successfully established I2P TCP-like stream to %s", host)
				updateProgress("Stream established. Performing TLS handshake...")
			}
			return conn, err
		},
		Insecure: true,
	}

	logrus.Debugf("Initiating Gemini protocol fetch for %s...", url)
	// Authenticate the Gemini request using our persistent Client Certificate
	resp, err := client.FetchWithCert(url, []byte(tlsCertStr), []byte(tlsKeyStr))
	if err != nil {
		now := time.Now().Format("15:04:05")
		logrus.Errorf("[%s] Gemini Fetch failed: %v", now, err)
		if strings.Contains(err.Error(), "CANT_REACH_PEER") || strings.Contains(err.Error(), "Can not reach peer") {
			return Document{}, fmt.Errorf("[%s] Can not reach peer over I2P.\n\nIf you just started the embedded router, it may take 5-15 minutes for the I2P network to build tunnels and populate the network database. Please try again shortly.", now)
		}
		return Document{}, fmt.Errorf("[%s] failed to fetch gemini over I2P: %w", now, err)
	}
	defer resp.Body.Close()
	logrus.Infof("Gemini fetch succeeded with status %d", resp.Status)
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

		// CRITICAL FIX: The go-i2p embedded router hardcodes its default reseed server
		// to an endpoint (reseed.i2pgit.org) that currently returns 404, causing bootstrap
		// to fail immediately. We must inject known-working default servers into the global
		// config pointer before starting the bridge.
		logger.Info("Injecting working reseed servers into global I2P configuration...")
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

		var err error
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

	docs := GetHardcodedDocuments()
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
	updateDocList := func(tagPath string) {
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

	docList.OnSelected = func(id widget.ListItemID) {
		renderDocument(filteredDocs[id], docView)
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

		docView.Objects = nil
		docView.Refresh()
		statusLabel.SetText(fmt.Sprintf("Loading %s...", url))

		progressCallback := func(msg string) {
			statusLabel.SetText(msg)
			logrus.Info("Status: " + msg) // Ensure status is explicitly logged
		}

		go func() {
			doc, err := fetchDocument(myApp, url, progressCallback)
			if err != nil {
				statusLabel.SetText("Error fetching document.")
				docView.Objects = nil
				errLabel := widget.NewLabel(fmt.Sprintf("Error fetching document:\n%v", err))
				errLabel.TextStyle = fyne.TextStyle{Bold: true}
				errLabel.Wrapping = fyne.TextWrapWord
				docView.Add(errLabel)
				docView.Refresh()
				return
			}
			statusLabel.SetText(fmt.Sprintf("Loaded %s", url))
			renderDocument(doc, docView)
		}()
	})

	settingsBtn := widget.NewButtonWithIcon("", theme.SettingsIcon(), func() {		addrEntry := widget.NewEntry()
		addrEntry.SetText(myApp.Preferences().StringWithFallback("samAddr", DefaultSamAddr))
		
		fontEntry := widget.NewEntry()
		fontEntry.SetText(fmt.Sprintf("%.1f", myApp.Preferences().FloatWithFallback("fontSize", DefaultFontSize)))

		items := []*widget.FormItem{
			widget.NewFormItem("SAM Bridge Address", addrEntry),
			widget.NewFormItem("Font Size", fontEntry),
		}

		dialog.ShowForm("Settings", "Save", "Cancel", items, func(saved bool) {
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
	})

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

	if tcpListener != nil {
		logrus.Info("Closing embedded TCP listener.")
		tcpListener.Close()
	}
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

func renderDocument(doc Document, docView *fyne.Container) {
	docView.Objects = nil
	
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
			btn := widget.NewButton("=> "+name, func() {
				fmt.Println("Link clicked:", l.URL())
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
