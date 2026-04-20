package main

import (
	"bytes"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"fmt"
	"image/color"
	"io"
	"net"
	neturl "net/url"
	"os"
	"strings"
	"sync"
	"time"

	"gioui.org/app"
	"gioui.org/font"
	"gioui.org/font/gofont"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	gemtext "github.com/mcecode/gemtext-parser"

	"github.com/go-i2p/i2pkeys"
	"github.com/go-i2p/sam3"
	gemini "github.com/makeworld-the-better-one/go-gemini"
	"github.com/sirupsen/logrus"
)

// DocWidget holds pre-allocated Gio widget state for one rendered Gemtext element.
// Pointer fields avoid copying widget internal state (which can contain event tags).
type DocWidget struct {
	kind    string           // "h1","h2","h3","text","link","list","quote","pre","blank"
	content string           // display text (already bullet-prefixed for list items)
	linkURL string           // only for "link"
	editor  *widget.Editor   // non-nil for text/list/quote/pre (selectable)
	link    *widget.Clickable // non-nil for "link"
}

func newReadOnlyEditor(s string) *widget.Editor {
	ed := new(widget.Editor)
	ed.ReadOnly = true
	ed.SingleLine = false
	ed.SetText(s)
	return ed
}

// buildDocWidgets converts a parsed Document into a slice of Gio widget holders.
// This is called once per fetch; each widget holds its own state across frames.
func buildDocWidgets(doc Document) []DocWidget {
	var result []DocWidget
	inPre := false
	var preLines []string

	flushPre := func() {
		if len(preLines) == 0 {
			return
		}
		content := strings.Join(preLines, "\n")
		ed := newReadOnlyEditor(content)
		result = append(result, DocWidget{kind: "pre", content: content, editor: ed})
		preLines = nil
	}

	for _, elem := range doc.Parsed {
		if inPre {
			if elem.Type() == gemtext.ElementTypes.PreformatToggle() {
				inPre = false
				flushPre()
			} else if elem.Type() == gemtext.ElementTypes.Text() {
				preLines = append(preLines, elem.(gemtext.Text).Text())
			}
			continue
		}

		switch {
		case elem.Type() == gemtext.ElementTypes.PreformatToggle():
			inPre = true

		case elem.Type() == gemtext.ElementTypes.Heading():
			h := elem.(gemtext.Heading)
			kind := "h1"
			if h.Level() == gemtext.HeadingLevels.SubHeading() {
				kind = "h2"
			} else if h.Level() == gemtext.HeadingLevels.SubSubHeading() {
				kind = "h3"
			}
			result = append(result, DocWidget{kind: kind, content: h.Text()})

		case elem.Type() == gemtext.ElementTypes.Link():
			l := elem.(gemtext.Link)
			name := l.Text()
			if name == "" {
				name = l.URL()
			}
			result = append(result, DocWidget{
				kind:    "link",
				content: name,
				linkURL: l.URL(),
				link:    new(widget.Clickable),
			})

		case elem.Type() == gemtext.ElementTypes.List():
			content := "• " + elem.(gemtext.List).Text()
			result = append(result, DocWidget{kind: "list", content: content, editor: newReadOnlyEditor(content)})

		case elem.Type() == gemtext.ElementTypes.Quote():
			content := elem.(gemtext.Quote).Text()
			result = append(result, DocWidget{kind: "quote", content: content, editor: newReadOnlyEditor(content)})

		case elem.Type() == gemtext.ElementTypes.Text():
			t := elem.(gemtext.Text).Text()
			if strings.TrimSpace(t) == "" {
				result = append(result, DocWidget{kind: "blank"})
			} else {
				result = append(result, DocWidget{kind: "text", content: t, editor: newReadOnlyEditor(t)})
			}
		}
	}

	if inPre {
		flushPre()
	}
	return result
}

// ── App state ─────────────────────────────────────────────────────────────────

type fetchResult struct {
	doc Document
	url string
	err error
}

type AppState struct {
	th     *material.Theme
	window *app.Window
	cfg    Config

	// Toolbar
	addrBar widget.Editor
	goBtn   widget.Clickable
	setBtn  widget.Clickable

	// Settings overlay
	showSettings bool
	setCfgAddr   widget.Editor
	setSave      widget.Clickable
	setCancel    widget.Clickable

	// Document
	docList    layout.List
	docWidgets []DocWidget
	pendingNav string // URL clicked during layout; applied next frame

	// State
	currentURL string
	loading    bool
	status     string
	statusErr  bool

	// Async fetch
	fetchCh chan fetchResult

	// Persistent SAM session
	samConn   *sam3.SAM
	samStream *sam3.StreamSession
	samMu     sync.Mutex
}

func main() {
	logrus.SetLevel(logrus.DebugLevel)
	logrus.SetOutput(os.Stdout)
	logrus.SetFormatter(&logrus.TextFormatter{FullTimestamp: true})

	go func() {
		logrus.Info("Mipzda-Gio starting")

		w := new(app.Window)
		w.Option(app.Title("Mipzda - I2P Gemini Portal"))
		w.Option(app.Size(unit.Dp(900), unit.Dp(650)))

		th := material.NewTheme()
		th.Shaper = text.NewShaper(text.WithCollection(gofont.Collection()))

		cfg := loadConfig()
		logrus.Infof("Config loaded: SAM address = %s", cfg.SAMAddr)

		// Generate TLS client identity on first run.
		if cfg.ClientTLSCert == "" || cfg.ClientTLSKey == "" {
			logrus.Info("Generating new TLS client identity")
			certPEM, keyPEM, err := GenerateSelfSignedCert()
			if err != nil {
				logrus.Fatalf("Failed to generate TLS identity: %v", err)
			}
			cfg.ClientTLSCert = string(certPEM)
			cfg.ClientTLSKey = string(keyPEM)
			if err := saveConfig(cfg); err != nil {
				logrus.Warnf("Failed to save initial config: %v", err)
			}
		}

		a := &AppState{
			th:      th,
			window:  w,
			cfg:     cfg,
			fetchCh: make(chan fetchResult, 1),
			status:  "Ready. Enter a gemini:// address above.",
		}
		a.addrBar.SingleLine = true
		a.addrBar.Submit = true
		a.setCfgAddr.SingleLine = true
		a.docList.Axis = layout.Vertical

		logrus.Info("Entering Gio event loop")
		if err := a.run(); err != nil {
			logrus.Fatal(err)
		}
		os.Exit(0)
	}()
	app.Main()
}

func (a *AppState) run() error {
	var ops op.Ops
	for {
		switch e := a.window.Event().(type) {
		case app.DestroyEvent:
			a.cleanup()
			return e.Err
		case app.FrameEvent:
			// Drain completed fetch (non-blocking) before rendering this frame.
			select {
			case r := <-a.fetchCh:
				a.loading = false
				if r.err != nil {
					logrus.Errorf("Fetch result error for %s: %v", r.url, r.err)
					a.status = r.err.Error()
					a.statusErr = true
					errText := fmt.Sprintf("Error fetching document:\n\n%v", r.err)
					a.docWidgets = []DocWidget{{
						kind:    "text",
						content: errText,
						editor:  newReadOnlyEditor(errText),
					}}
				} else {
					logrus.Infof("Fetch result received: %s (%d widgets)", r.url, len(buildDocWidgets(r.doc)))
					a.currentURL = r.url
					a.status = "Loaded " + r.url
					a.statusErr = false
					a.docWidgets = buildDocWidgets(r.doc)
				}
			default:
			}

			gtx := app.NewContext(&ops, e)
			a.layout(gtx)
			e.Frame(gtx.Ops)
		}
	}
}

// ── Layout ────────────────────────────────────────────────────────────────────

var (
	colorLink  = color.NRGBA{R: 0x22, G: 0x66, B: 0xCC, A: 0xFF}
	colorQuote = color.NRGBA{R: 0x77, G: 0x77, B: 0x77, A: 0xFF}
	colorErr   = color.NRGBA{R: 0xCC, G: 0x22, B: 0x22, A: 0xFF}
)

func (a *AppState) layout(gtx layout.Context) {
	logrus.Debugf("layout: constraints max=%v", gtx.Constraints.Max)

	// Fill the window background explicitly. On Android the EGL surface starts
	// black; without this the text (dark on dark) is invisible.
	defer clip.Rect{Max: gtx.Constraints.Max}.Push(gtx.Ops).Pop()
	paint.Fill(gtx.Ops, a.th.Bg)

	if a.showSettings {
		a.layoutSettingsPanel(gtx)
		return
	}

	layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return a.layoutToolbar(gtx)
		}),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			return a.layoutDocument(gtx)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return a.layoutStatusBar(gtx)
		}),
	)

	// Consume pending link navigation set during document layout.
	if a.pendingNav != "" && !a.loading {
		url := a.pendingNav
		a.pendingNav = ""
		a.navigate(url)
	}
}

func (a *AppState) layoutToolbar(gtx layout.Context) layout.Dimensions {
	return layout.Inset{
		Top: unit.Dp(4), Bottom: unit.Dp(4),
		Left: unit.Dp(8), Right: unit.Dp(8),
	}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				dims := material.Editor(a.th, &a.addrBar, "gemini://example.b32.i2p/").Layout(gtx)
				// Consume address-bar events with the same gtx used to lay it out.
				for {
					ev, ok := a.addrBar.Update(gtx)
					if !ok {
						break
					}
					if _, ok := ev.(widget.SubmitEvent); ok {
						url := strings.TrimSpace(a.addrBar.Text())
						logrus.Debugf("Address bar submit: %q", url)
						a.navigate(url)
					}
				}
				return dims
			}),
			layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				// In Gio v0.9, Clickable.layout() drains the gesture queue before
				// returning, so Clicked/Update must be called BEFORE Layout.
				if a.goBtn.Clicked(gtx) {
					url := strings.TrimSpace(a.addrBar.Text())
					logrus.Debugf("Go button clicked: address bar text = %q", url)
					a.navigate(url)
				}
				return material.Button(a.th, &a.goBtn, "Go").Layout(gtx)
			}),
			layout.Rigid(layout.Spacer{Width: unit.Dp(4)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if a.setBtn.Clicked(gtx) {
					logrus.Debug("Settings button clicked")
					a.showSettings = true
					a.setCfgAddr.SetText(a.cfg.SAMAddr)
				}
				return material.Button(a.th, &a.setBtn, "Settings").Layout(gtx)
			}),
		)
	})
}

func (a *AppState) layoutDocument(gtx layout.Context) layout.Dimensions {
	inset := layout.Inset{Left: unit.Dp(12), Right: unit.Dp(12)}
	return inset.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return a.docList.Layout(gtx, len(a.docWidgets), func(gtx layout.Context, i int) layout.Dimensions {
			return a.layoutDocWidget(gtx, &a.docWidgets[i])
		})
	})
}

func (a *AppState) layoutDocWidget(gtx layout.Context, w *DocWidget) layout.Dimensions {
	pad := layout.Inset{Top: unit.Dp(2), Bottom: unit.Dp(2)}

	switch w.kind {
	case "h1":
		return pad.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return material.H4(a.th, w.content).Layout(gtx)
		})
	case "h2":
		return pad.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return material.H5(a.th, w.content).Layout(gtx)
		})
	case "h3":
		return pad.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return material.H6(a.th, w.content).Layout(gtx)
		})

	case "text":
		return pad.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			ed := material.Editor(a.th, w.editor, "")
			return ed.Layout(gtx)
		})

	case "list":
		return pad.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			ed := material.Editor(a.th, w.editor, "")
			return ed.Layout(gtx)
		})

	case "quote":
		return pad.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Left: unit.Dp(16)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				ed := material.Editor(a.th, w.editor, "")
				ed.Color = colorQuote
				return ed.Layout(gtx)
			})
		})

	case "pre":
		return pad.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			ed := material.Editor(a.th, w.editor, "")
			ed.Font = font.Font{Typeface: "Go Mono"}
			return ed.Layout(gtx)
		})

	case "link":
		dims := w.link.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return pad.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				l := material.Body1(a.th, "=> "+w.content)
				l.Color = colorLink
				return l.Layout(gtx)
			})
		})
		if w.link.Clicked(gtx) && a.pendingNav == "" {
			a.pendingNav = w.linkURL
		}
		return dims

	default: // "blank"
		return layout.Spacer{Height: unit.Dp(6)}.Layout(gtx)
	}
}

func (a *AppState) layoutStatusBar(gtx layout.Context) layout.Dimensions {
	return layout.Inset{
		Top: unit.Dp(4), Bottom: unit.Dp(4),
		Left: unit.Dp(8), Right: unit.Dp(8),
	}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		l := material.Caption(a.th, a.status)
		if a.statusErr {
			l.Color = colorErr
		}
		return l.Layout(gtx)
	})
}

func (a *AppState) layoutSettingsPanel(gtx layout.Context) layout.Dimensions {
	// Fill background
	defer clip.Rect{Max: gtx.Constraints.Max}.Push(gtx.Ops).Pop()
	paint.Fill(gtx.Ops, a.th.Bg)

	return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Max.X = gtx.Dp(unit.Dp(400))
		gtx.Constraints.Min.X = gtx.Constraints.Max.X

		return layout.UniformInset(unit.Dp(24)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return material.H5(a.th, "Settings").Layout(gtx)
				}),
				layout.Rigid(layout.Spacer{Height: unit.Dp(16)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return material.Body1(a.th, "SAM Bridge Address").Layout(gtx)
				}),
				layout.Rigid(layout.Spacer{Height: unit.Dp(4)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return material.Editor(a.th, &a.setCfgAddr, "host:port").Layout(gtx)
				}),
				layout.Rigid(layout.Spacer{Height: unit.Dp(24)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Horizontal}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							if a.setSave.Clicked(gtx) {
								a.handleSettingsSave(gtx)
							}
							return material.Button(a.th, &a.setSave, "Save").Layout(gtx)
						}),
						layout.Rigid(layout.Spacer{Width: unit.Dp(12)}.Layout),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							if a.setCancel.Clicked(gtx) {
								a.showSettings = false
							}
							return material.Button(a.th, &a.setCancel, "Cancel").Layout(gtx)
						}),
					)
				}),
			)
		})
	})
}

func (a *AppState) handleSettingsSave(_ layout.Context) {
	newAddr := strings.TrimSpace(a.setCfgAddr.Text())
	logrus.Infof("Settings saved: SAM address %q -> %q", a.cfg.SAMAddr, newAddr)
	a.cfg.SAMAddr = newAddr
	// Reset session so next fetch uses new address.
	a.samMu.Lock()
	if a.samStream != nil {
		a.samStream.Close()
		a.samStream = nil
	}
	if a.samConn != nil {
		a.samConn.Close()
		a.samConn = nil
	}
	a.samMu.Unlock()
	if err := saveConfig(a.cfg); err != nil {
		logrus.Errorf("Failed to save config: %v", err)
		a.status = "Failed to save settings: " + err.Error()
		a.statusErr = true
	} else {
		a.status = "Settings saved."
		a.statusErr = false
	}
	a.showSettings = false
}

// ── Navigation & Fetch ────────────────────────────────────────────────────────

func (a *AppState) navigate(rawURL string) {
	if rawURL == "" {
		logrus.Debug("navigate: ignoring empty URL")
		return
	}
	if a.loading {
		logrus.Debugf("navigate: ignoring %q — fetch already in progress", rawURL)
		return
	}

	// Resolve relative URLs against current page.
	if !strings.HasPrefix(rawURL, "gemini://") && a.currentURL != "" {
		base, err := neturl.Parse(a.currentURL)
		if err == nil {
			ref, err := neturl.Parse(rawURL)
			if err == nil {
				resolved := base.ResolveReference(ref).String()
				logrus.Debugf("navigate: resolved %q -> %q", rawURL, resolved)
				rawURL = resolved
			}
		}
	}

	logrus.Infof("Navigating to %s", rawURL)
	a.addrBar.SetText(rawURL)
	a.docWidgets = nil
	a.loading = true
	a.status = "Loading " + rawURL + "..."
	a.statusErr = false
	a.window.Invalidate()

	url := rawURL
	go func() {
		logrus.Debugf("Fetch goroutine started for %s", url)
		doc, err := a.fetchDocument(url)
		if err != nil {
			logrus.Errorf("Fetch failed for %s: %v", url, err)
		} else {
			logrus.Infof("Fetch succeeded for %s (%d elements)", url, len(doc.Parsed))
		}
		a.fetchCh <- fetchResult{doc: doc, url: url, err: err}
		a.window.Invalidate()
	}()
}

// ensureSession lazily creates and caches the SAM connection and stream session.
func (a *AppState) ensureSession() error {
	a.samMu.Lock()
	defer a.samMu.Unlock()

	if a.samStream != nil {
		logrus.Debug("SAM session already established; reusing")
		return nil
	}

	logrus.Infof("Connecting to SAM bridge at %s", a.cfg.SAMAddr)
	sam, err := sam3.NewSAM(a.cfg.SAMAddr)
	if err != nil {
		return fmt.Errorf("failed to connect to SAM bridge at %s: %w\n\nIs i2pd running?", a.cfg.SAMAddr, err)
	}
	logrus.Infof("Connected to SAM bridge at %s", a.cfg.SAMAddr)
	samHost, samPort, _ := net.SplitHostPort(a.cfg.SAMAddr)
	sam.Config.SamHost = samHost
	sam.Config.SamPort = samPort

	var keys i2pkeys.I2PKeys
	if a.cfg.ClientI2PKeys == "" {
		logrus.Debug("No saved I2P keys; generating new EdDSA keys")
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
		a.cfg.ClientI2PKeys = buf.String()
		_ = saveConfig(a.cfg)
		logrus.Debugf("I2P client destination: %s", keys.Addr().Base32())
	} else {
		logrus.Debug("Loading saved I2P client keys")
		keys, err = i2pkeys.LoadKeysIncompat(strings.NewReader(a.cfg.ClientI2PKeys))
		if err != nil {
			sam.Close()
			return fmt.Errorf("failed to parse saved I2P keys: %w", err)
		}
		logrus.Debugf("I2P client destination: %s", keys.Addr().Base32())
	}

	sessionID := fmt.Sprintf("mipzda-gio-%d", time.Now().UnixNano())
	logrus.Debugf("Creating stream session %q", sessionID)
	stream, err := sam.NewStreamSession(sessionID, keys, sam3.Options_Default)
	if err != nil {
		sam.Close()
		return fmt.Errorf("failed to create I2P stream session: %w", err)
	}

	a.samConn = sam
	a.samStream = stream
	logrus.Info("I2P stream session established")
	return nil
}

func (a *AppState) checkTOFU(host string, cert *x509.Certificate) error {
	fp := sha256.Sum256(cert.Raw)
	fpHex := hex.EncodeToString(fp[:])

	if a.cfg.TOFUPins == nil {
		a.cfg.TOFUPins = make(map[string]string)
	}
	stored, known := a.cfg.TOFUPins[host]
	if !known {
		a.cfg.TOFUPins[host] = fpHex
		_ = saveConfig(a.cfg)
		logrus.Infof("TOFU: trusting new certificate for %s (%s...)", host, fpHex[:16])
		return nil
	}
	if stored != fpHex {
		return fmt.Errorf(
			"TOFU certificate mismatch for %s\nPinned:   %s...\nReceived: %s...\n\nThe server's identity has changed.",
			host, stored[:16], fpHex[:16],
		)
	}
	return nil
}

func (a *AppState) fetchDocument(rawURL string) (Document, error) {
	logrus.Infof("fetchDocument: %s", rawURL)

	if !strings.HasPrefix(rawURL, "gemini://") {
		return Document{}, fmt.Errorf("scheme must be gemini://")
	}
	parsed, err := neturl.Parse(rawURL)
	if err != nil {
		return Document{}, fmt.Errorf("invalid URL: %w", err)
	}
	host := parsed.Hostname()

	logrus.Debug("Ensuring SAM session")
	if err := a.ensureSession(); err != nil {
		return Document{}, err
	}

	a.samMu.Lock()
	stream := a.samStream
	a.samMu.Unlock()

	logrus.Debugf("Building Gemini client for host %q", host)
	client := &gemini.Client{
		// NoHostnameCheck: b32.i2p addresses are not valid TLS SNI hostnames.
		// NoTimeCheck: self-signed certs on hidden services often have unusual validity windows.
		// TOFU (below) provides the identity guarantee instead.
		NoHostnameCheck: true,
		NoTimeCheck:     true,
		Proxy: func(_ *net.Dialer, addr string) (net.Conn, error) {
			dialHost, _, err := net.SplitHostPort(addr)
			if err != nil {
				dialHost = addr
			}
			logrus.Infof("Dialing I2P destination %s", dialHost)
			conn, err := stream.DialI2P(i2pkeys.I2PAddr(dialHost))
			if err != nil {
				logrus.Errorf("DialI2P failed for %s: %v", dialHost, err)
				// The session appears broken; reset so the next fetch recreates it.
				a.samMu.Lock()
				if a.samStream == stream {
					logrus.Warn("Resetting broken SAM session")
					a.samStream.Close()
					a.samStream = nil
					a.samConn.Close()
					a.samConn = nil
				}
				a.samMu.Unlock()
				return nil, err
			}
			logrus.Infof("I2P stream established to %s", dialHost)
			return conn, nil
		},
	}

	logrus.Debugf("Sending Gemini request to %s", rawURL)
	resp, err := client.FetchWithCert(rawURL, []byte(a.cfg.ClientTLSCert), []byte(a.cfg.ClientTLSKey))
	if err != nil {
		if strings.Contains(err.Error(), "CANT_REACH_PEER") || strings.Contains(err.Error(), "Can not reach peer") {
			return Document{}, fmt.Errorf("cannot reach peer over I2P\n\nIf tunnels were just built, please wait a minute and try again.")
		}
		return Document{}, fmt.Errorf("gemini fetch failed: %w", err)
	}
	defer resp.Body.Close()
	logrus.Infof("Gemini response: status %d, meta %q", resp.Status, resp.Meta)

	if resp.Cert != nil {
		logrus.Debugf("Checking TOFU for host %q", host)
		if err := a.checkTOFU(host, resp.Cert); err != nil {
			return Document{}, err
		}
	} else {
		logrus.Warnf("No TLS certificate in response from %s (TOFU skipped)", host)
	}

	if resp.Status != 20 {
		return Document{}, fmt.Errorf("server returned %d: %s", resp.Status, resp.Meta)
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return Document{}, fmt.Errorf("failed to read response body: %w", err)
	}
	logrus.Debugf("Response body: %d bytes", len(body))

	doc := ParseGemtext(string(body))
	logrus.Debugf("Parsed document: title=%q, %d elements", doc.Title, len(doc.Parsed))
	return doc, nil
}

func (a *AppState) cleanup() {
	logrus.Info("Shutting down: closing SAM session")
	a.samMu.Lock()
	defer a.samMu.Unlock()
	if a.samStream != nil {
		a.samStream.Close()
	}
	if a.samConn != nil {
		a.samConn.Close()
	}
}
