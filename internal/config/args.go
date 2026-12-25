package config

import "strings"

// SubtitleLangsArg and SponsorBlockArg format DaemonConfig fields into the
// comma-joined argument strings the yt-dlp consumers (downloader, youtube)
// expect. They live on DaemonConfig — the single source both the api and
// downloader packages read — rather than being duplicated in each consumer.

// SubtitleLangsArg joins the configured subtitle languages into yt-dlp's
// comma-separated --sub-langs form (empty when none are configured).
func (c *DaemonConfig) SubtitleLangsArg() string {
	if len(c.SubtitleLangs) == 0 {
		return ""
	}
	return strings.Join(c.SubtitleLangs, ",")
}

// SponsorBlockArg joins the enabled SponsorBlock categories into yt-dlp's
// comma-separated form (empty when SponsorBlock is off or no categories are set).
func (c *DaemonConfig) SponsorBlockArg() string {
	if !c.SponsorBlock || len(c.SponsorBlockCats) == 0 {
		return ""
	}
	var out strings.Builder
	out.WriteString(c.SponsorBlockCats[0])
	for _, cat := range c.SponsorBlockCats[1:] {
		out.WriteString("," + cat)
	}
	return out.String()
}

// CookieArgs returns the yt-dlp cookie flags for the configured auth source: an
// explicit cookies file takes precedence over a browser cookie jar. It is nil when
// neither is set. Single-sourcing these flags keeps the cookie precedence identical
// across every yt-dlp invocation (listing, detail, transcript, download) (L-5).
func (c *DaemonConfig) CookieArgs() []string {
	switch {
	case c.CookiesFile != "":
		return []string{"--cookies", c.CookiesFile}
	case c.Browser != "":
		return []string{"--cookies-from-browser", c.Browser}
	default:
		return nil
	}
}
