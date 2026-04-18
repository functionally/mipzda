module mipzda-server

go 1.26.1

require (
	git.sr.ht/~adnano/go-gemini v0.2.6
	github.com/go-i2p/i2pkeys v0.0.0-20241108200332-e4f5ccdff8c4
	github.com/go-i2p/sam3 v0.33.92
	gopkg.in/yaml.v3 v3.0.1
)

require (
	github.com/sirupsen/logrus v1.9.3 // indirect
	golang.org/x/net v0.25.0 // indirect
	golang.org/x/sys v0.27.0 // indirect
	golang.org/x/text v0.15.0 // indirect
)

replace github.com/go-i2p/sam3 => github.com/eyedeekay/sam3 v0.33.10-0.20241116212238-ba5b2ca8536d
