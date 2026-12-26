// SPDX-License-Identifier: AGPL-3.0-only

package relay

import (
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
)

// Settings are the relay's environment variables, read and checked.
type Settings struct {
	Origin  string
	Listen  string
	Data    string
	Apple   *AppleKey
	Limits  Limits
	Trusted []netip.Prefix
}

var (
	appleID  = regexp.MustCompile(`^[A-Z0-9]{10}$`)
	bundleID = regexp.MustCompile(`^[A-Za-z0-9.-]{3,155}$`)
)

// FromEnv reads the settings. Apple's four belong together: with none of them the relay
// runs and is not set up, and with some of them it does not start, because that is a
// mistake and not a choice.
func FromEnv(get func(string) string) (Settings, error) {
	s := Settings{Listen: ":8090", Data: "/var/lib/mailroom-relay/endpoints.jsonl", Limits: DefaultLimits()}
	origin := strings.TrimSpace(get("MAILROOM_RELAY_ORIGIN"))
	u, err := url.Parse(origin)
	if err != nil || u.Scheme != "https" || u.Host == "" || origin != "https://"+u.Host || strings.ToLower(origin) != origin {
		return s, errors.New("MAILROOM_RELAY_ORIGIN must be the relay's https address in lower case, without a path: https://push.example.com")
	}
	s.Origin = origin
	if v := get("MAILROOM_RELAY_LISTEN"); v != "" {
		s.Listen = v
	}
	if v := get("MAILROOM_RELAY_DATA"); v != "" {
		s.Data = v
	}
	for name, into := range map[string]*int{
		"MAILROOM_RELAY_MESSAGES_PER_HOUR":          &s.Limits.Messages,
		"MAILROOM_RELAY_NEW_ENDPOINTS_PER_HOUR":     &s.Limits.NewEndpoints,
		"MAILROOM_RELAY_ALL_NEW_ENDPOINTS_PER_HOUR": &s.Limits.NewEndpointsAll,
	} {
		if v := get(name); v != "" {
			n, err := strconv.Atoi(v)
			if err != nil || n < 1 {
				return s, fmt.Errorf("%s must be a whole number above 0", name)
			}
			*into = n
		}
	}
	for _, p := range strings.FieldsFunc(get("MAILROOM_RELAY_TRUSTED_PROXIES"), func(r rune) bool { return r == ',' || r == ' ' }) {
		prefix, err := netip.ParsePrefix(p)
		if err != nil {
			ip, ierr := netip.ParseAddr(p)
			if ierr != nil {
				return s, fmt.Errorf("MAILROOM_RELAY_TRUSTED_PROXIES: %q is not an address or a range", p)
			}
			prefix = netip.PrefixFrom(ip, ip.BitLen())
		}
		s.Trusted = append(s.Trusted, prefix.Masked())
	}

	file, id, team, bundle := get("MAILROOM_RELAY_APPLE_KEY_FILE"), get("MAILROOM_RELAY_APPLE_KEY_ID"), get("MAILROOM_RELAY_APPLE_TEAM_ID"), get("MAILROOM_RELAY_APPLE_TOPIC")
	if file == "" && id == "" && team == "" && bundle == "" {
		return s, nil
	}
	if file == "" || !appleID.MatchString(id) || !appleID.MatchString(team) || !bundleID.MatchString(bundle) {
		return s, errors.New("MAILROOM_RELAY_APPLE_KEY_FILE, _KEY_ID and _TEAM_ID (ten letters and digits each) and _TOPIC (the app's bundle id) are needed together")
	}
	raw, err := os.ReadFile(file)
	if err != nil {
		return s, fmt.Errorf("MAILROOM_RELAY_APPLE_KEY_FILE: %w", err)
	}
	key, err := ParseAppleKey(raw)
	if err != nil {
		return s, err
	}
	s.Apple = &AppleKey{Key: key, KeyID: id, TeamID: team, Topic: bundle}
	return s, nil
}
