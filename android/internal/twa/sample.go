package twa

import "encoding/base64"

// SampleIcon is the favicon RAK's app template ships.
const SampleIcon = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 32 32">` +
	`<rect width="32" height="32" rx="8" fill="#1c1917"/><circle cx="16" cy="16" r="6" fill="#fafaf9"/></svg>`

// SampleRequest is a build of a made-up app, signed with the keystore given: what
// the image's warm-up builds, and the tests.
func SampleRequest(kind string, p12 []byte, password, alias string) Request {
	return Request{
		Kind:            kind,
		PackageID:       "live.inframan.apnidukaan",
		AppName:         "Apni Dukaan · Sidhpura",
		LauncherName:    "Apni Dukaan",
		Host:            "web-apni-dukaan-sidhpura-s-bpx7z.prod-f498af8b.alpha.inframan.live",
		StartPath:       "/",
		ThemeColor:      "#136c3a",
		BackgroundColor: "#fbf8f1",
		IconSVG:         SampleIcon,
		VersionCode:     1,
		VersionName:     "1.0.0",
		Signing: Signing{
			P12:      base64.StdEncoding.EncodeToString(p12),
			Password: password,
			Alias:    alias,
		},
	}
}
