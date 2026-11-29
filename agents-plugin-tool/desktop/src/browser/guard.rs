// The navigation guard of the isolated browser children (the web card's native
// webviews). A child may show only a public http(s) page: it must never reach
// the dashboard (a loopback origin carrying the login cookie), a service on the
// user's own machine or network, or a scheme that reads local data. Every
// top-level navigation, frame navigation and popup of a child passes `check`.
//
// This judges the URL as written. A public name that resolves to a private
// address (DNS rebinding, `localtest.me`) is outside what a URL check can
// see; the dashboard's own port is refused for every host as a backstop, and
// the child holds no shell permission (browser.rs, `child_holds_no_permission`)
// so a page that gets that far still has no native authority.
//
// The Phase 0 security boundary, exactly:
//   - GUARDED: where a child navigates (top document, every frame, popups,
//     redirects), by this module.
//   - ISOLATED: what a child can read of the dashboard's session. Its cookie
//     store is its own (profile.rs), so the dashboard's login cookie is never
//     sent by a child, and no dashboard bridge or permission reaches it.
//   - NOT GUARDED: the subresource requests of a public page (fetch, XHR,
//     WebSocket, images, forms posted by script) to loopback or private
//     addresses. Neither `on_navigation` nor `on_new_window` sees them, and
//     blocking them needs engine hooks (a macOS WKContentRuleList, a Windows
//     WebView2 WebResourceRequested filter) that Phase 0 does not install.
//     Such a request carries no dashboard cookie, but it can reach a service
//     that trusts the local network. Phase 1 tracks that work; until then the
//     isolated browser must not be described as blocking local-network access.

use std::net::{Ipv4Addr, Ipv6Addr};

use url::{Host, Url};

/// The longest URL a bridge message may carry, in bytes.
pub const MAX_URL: usize = 2048;

/// Why a URL may not load in a browser child. `code` is the stable word the
/// dashboard shows and logs.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum Refusal {
    /// The text is not a URL at all.
    Invalid,
    Scheme,
    Credentials,
    NoHost,
    LocalName,
    PrivateAddress,
    DashboardPort,
    TooLong,
}

impl Refusal {
    pub fn code(self) -> &'static str {
        match self {
            Refusal::Invalid => "invalid",
            Refusal::Scheme => "scheme",
            Refusal::Credentials => "credentials",
            Refusal::NoHost => "no_host",
            Refusal::LocalName => "local_name",
            Refusal::PrivateAddress => "private_address",
            Refusal::DashboardPort => "dashboard_port",
            Refusal::TooLong => "too_long",
        }
    }
}

/// Parses `raw` and judges it. The URL that comes back is what the child loads.
pub fn parse(raw: &str, dashboard: Option<&Url>) -> Result<Url, Refusal> {
    if raw.len() > MAX_URL {
        return Err(Refusal::TooLong);
    }
    let url = Url::parse(raw.trim()).map_err(|_| Refusal::Invalid)?;
    check(&url, dashboard).map(|()| url)
}

/// Allows only `http` and `https` to a public host: no credentials in the URL,
/// no loopback, private, link-local, shared or reserved address, no local
/// name, and never the dashboard's own port.
pub fn check(url: &Url, dashboard: Option<&Url>) -> Result<(), Refusal> {
    if !matches!(url.scheme(), "http" | "https") {
        return Err(Refusal::Scheme);
    }
    if !url.username().is_empty() || url.password().is_some() {
        return Err(Refusal::Credentials);
    }
    if let Some(root) = dashboard {
        if url.port_or_known_default().is_some()
            && url.port_or_known_default() == root.port_or_known_default()
        {
            return Err(Refusal::DashboardPort);
        }
    }
    match url.host() {
        None => Err(Refusal::NoHost),
        Some(Host::Domain(name)) => domain(name),
        Some(Host::Ipv4(address)) => v4(address),
        Some(Host::Ipv6(address)) => v6(address),
    }
}

/// The verdict for a navigation a child's engine reports (`on_navigation`).
/// The engine reports every frame's navigation without saying which frame, so
/// the two inert `about:` documents a page makes for its own frames pass; they
/// load nothing but what the page already holds. Everything else is `check`.
pub fn allows_navigation(url: &Url, dashboard: Option<&Url>) -> Result<(), Refusal> {
    if matches!(url.as_str(), "about:blank" | "about:srcdoc") {
        return Ok(());
    }
    check(url, dashboard)
}

fn domain(name: &str) -> Result<(), Refusal> {
    let name = name.trim_end_matches('.').to_ascii_lowercase();
    if name.is_empty() {
        return Err(Refusal::NoHost);
    }
    // A name with no dot resolves through the machine's search domains, so it
    // names a host of the local network.
    if !name.contains('.') {
        return Err(Refusal::LocalName);
    }
    const LOCAL_SUFFIXES: [&str; 10] = [
        "localhost",
        "local",
        "localdomain",
        "internal",
        "intranet",
        "lan",
        "corp",
        "home",
        "private",
        "home.arpa",
    ];
    if LOCAL_SUFFIXES.iter().any(|suffix| {
        name.strip_suffix(suffix)
            .is_some_and(|rest| rest.ends_with('.'))
    }) {
        return Err(Refusal::LocalName);
    }
    Ok(())
}

fn v4(a: Ipv4Addr) -> Result<(), Refusal> {
    let [o0, o1, o2, _] = a.octets();
    let private = o0 == 0 // "this network", 0.0.0.0
        || o0 == 10
        || (o0 == 100 && (64..=127).contains(&o1)) // shared address space (CGNAT)
        || o0 == 127 // loopback
        || (o0 == 169 && o1 == 254) // link-local
        || (o0 == 172 && (16..=31).contains(&o1))
        || (o0 == 192 && o1 == 0 && (o2 == 0 || o2 == 2)) // IETF protocol, TEST-NET-1
        || (o0 == 192 && o1 == 88 && o2 == 99) // 6to4 relay anycast (deprecated)
        || (o0 == 192 && o1 == 168)
        || (o0 == 198 && (o1 == 18 || o1 == 19)) // benchmarking
        || (o0 == 198 && o1 == 51 && o2 == 100) // TEST-NET-2
        || (o0 == 203 && o1 == 0 && o2 == 113) // TEST-NET-3
        || o0 >= 224; // multicast, reserved, broadcast
    if private {
        Err(Refusal::PrivateAddress)
    } else {
        Ok(())
    }
}

fn v6(a: Ipv6Addr) -> Result<(), Refusal> {
    let s = a.segments();
    // Forms that carry an IPv4 address take that address's verdict: mapped
    // (::ffff:a.b.c.d), SIIT (::ffff:0:a.b.c.d), compatible (::a.b.c.d),
    // NAT64 (64:ff9b::/96) and 6to4 (2002::/16).
    let embedded = |hi: u16, lo: u16| Ipv4Addr::new((hi >> 8) as u8, hi as u8, (lo >> 8) as u8, lo as u8);
    if s[..5] == [0; 5] && s[5] == 0xffff {
        return v4(embedded(s[6], s[7]));
    }
    if s[..4] == [0; 4] && s[4] == 0xffff && s[5] == 0 {
        return v4(embedded(s[6], s[7]));
    }
    if s[..6] == [0; 6] {
        // `::` and `::1` land here too: 0.0.0.0 and 0.0.0.1 are refused.
        return v4(embedded(s[6], s[7]));
    }
    if s[0] == 0x64 && s[1] == 0xff9b && s[2..6] == [0; 4] {
        return v4(embedded(s[6], s[7]));
    }
    if s[0] == 0x2002 {
        return v4(embedded(s[1], s[2]));
    }
    let private = (s[0] & 0xfe00) == 0xfc00 // unique local fc00::/7
        || (s[0] & 0xffc0) == 0xfe80 // link-local
        || (s[0] & 0xffc0) == 0xfec0 // site-local (deprecated)
        || (s[0] & 0xff00) == 0xff00 // multicast
        || (s[0] == 0x2001 && s[1] == 0) // Teredo
        || (s[0] == 0x2001 && s[1] == 0x0db8) // documentation
        || (s[0] == 0x3fff && s[1] & 0xf000 == 0) // documentation 3fff::/20
        || (s[0] == 0x0064 && s[1] == 0xff9b && s[2] == 1) // local-use NAT64 64:ff9b:1::/48
        || (s[0] == 0x0100 && s[1..4] == [0; 3]); // discard-only
    if private {
        Err(Refusal::PrivateAddress)
    } else {
        Ok(())
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn pin() -> Url {
        Url::parse("http://127.0.0.1:49015/").unwrap()
    }

    fn verdict(raw: &str) -> Result<(), Refusal> {
        check(&Url::parse(raw).unwrap(), Some(&pin()))
    }

    #[test]
    fn public_http_and_https_pages_are_allowed() {
        for raw in [
            "https://example.com/",
            "http://example.com/path?q=1#frag",
            "https://www.example.co.kr:8443/a/b",
            "https://sub.domain.example.org/",
            "http://93.184.216.34/",
            "https://[2606:4700:4700::1111]/",
            "https://1.1.1.1/",
            "http://8.8.8.8:8080/",
            "https://172.15.0.1/",
            "https://172.32.0.1/",
            "https://100.63.255.255/",
            "https://100.128.0.1/",
            "https://192.169.0.1/",
            "https://localhost.example.com/",
            "https://notlocal.com/",
            "https://lan.example.com/",
            "https://corp.example.com/",
            "https://home.example.com/",
            "https://private.example.com/",
            "https://notcorp.com/",
            "https://[2001:4860:4860::8888]/",
        ] {
            assert_eq!(verdict(raw), Ok(()), "{raw}");
        }
    }

    #[test]
    fn engine_navigations_pass_the_two_inert_about_documents_and_nothing_else_extra() {
        let url = |raw: &str| Url::parse(raw).unwrap();
        for raw in ["about:blank", "about:srcdoc"] {
            assert_eq!(allows_navigation(&url(raw), Some(&pin())), Ok(()), "{raw}");
        }
        // Everything else is the strict rule, with the same refusals.
        assert_eq!(allows_navigation(&url("https://example.com/"), Some(&pin())), Ok(()));
        for (raw, why) in [
            ("about:config", Refusal::Scheme),
            ("about:blank#x", Refusal::Scheme),
            ("data:text/html,x", Refusal::Scheme),
            ("javascript:alert(1)", Refusal::Scheme),
            ("http://127.0.0.1:49015/", Refusal::DashboardPort),
            ("http://127.0.0.1:3000/", Refusal::PrivateAddress),
            ("https://example.com:49015/", Refusal::DashboardPort),
        ] {
            assert_eq!(allows_navigation(&url(raw), Some(&pin())), Err(why), "{raw}");
        }
    }

    #[test]
    fn schemes_other_than_http_and_https_are_refused() {
        for raw in [
            "file:///etc/passwd",
            "file://localhost/etc/passwd",
            "tauri://localhost/index.html",
            "ipc://localhost/cmd",
            "ws://example.com/",
            "wss://example.com/",
            "javascript:alert(1)",
            "data:text/html,<h1>x</h1>",
            "blob:https://example.com/uuid",
            "about:blank",
            "mailto:a@example.com",
            "ftp://example.com/",
            "view-source:https://example.com/",
            "chrome://settings",
        ] {
            assert_eq!(verdict(raw), Err(Refusal::Scheme), "{raw}");
        }
    }

    #[test]
    fn credentials_in_the_url_are_refused() {
        for raw in [
            "https://user@example.com/",
            "https://user:secret@example.com/",
            "https://:secret@example.com/",
        ] {
            assert_eq!(verdict(raw), Err(Refusal::Credentials), "{raw}");
        }
    }

    #[test]
    fn loopback_hosts_in_every_spelling_are_refused() {
        for raw in [
            "http://localhost/",
            "http://localhost:3000/",
            "http://LOCALHOST/",
            "http://localhost./",
            "http://app.localhost/",
            "https://tauri.localhost/index.html",
            "http://ipc.localhost/cmd",
            "http://127.0.0.1/",
            "http://127.0.0.1:3000/",
            "http://127.255.255.254/",
            "http://127.1/",
            "http://0x7f.0.0.1/",
            "http://0177.0.0.1/",
            "http://2130706433/",
            "http://[::1]/",
            "http://[::1]:3000/",
            "http://[0:0:0:0:0:0:0:1]/",
            "http://[::ffff:127.0.0.1]/",
            "http://[::ffff:7f00:1]/",
            "http://0.0.0.0/",
            "http://0.0.0.0:3000/",
            "http://[::]/",
            "http://0/",
        ] {
            assert!(verdict(raw).is_err(), "{raw}");
        }
        assert_eq!(verdict("http://127.0.0.1/"), Err(Refusal::PrivateAddress));
        assert_eq!(verdict("http://localhost/"), Err(Refusal::LocalName));
    }

    #[test]
    fn private_link_local_and_shared_ranges_are_refused() {
        for raw in [
            "http://10.0.0.1/",
            "http://10.255.255.255/",
            "http://172.16.0.1/",
            "http://172.31.255.255/",
            "http://192.168.0.1/",
            "http://192.168.255.255:8080/",
            "http://169.254.0.1/",
            "http://169.254.169.254/latest/meta-data/",
            "http://100.64.0.1/",
            "http://100.127.255.255/",
            "http://192.0.0.1/",
            "http://192.0.2.1/",
            "http://198.18.0.1/",
            "http://198.19.255.255/",
            "http://198.51.100.1/",
            "http://203.0.113.1/",
            "http://224.0.0.1/",
            "http://239.255.255.250/",
            "http://240.0.0.1/",
            "http://255.255.255.255/",
            "http://[fe80::1]/",
            "http://[febf::1]/",
            "http://[fc00::1]/",
            "http://[fd12:3456:789a::1]/",
            "http://[fec0::1]/",
            "http://[ff02::1]/",
            "http://[2001:db8::1]/",
            "http://[2001:0:4136:e378::1]/",
            "http://[100::1]/",
            "http://[::ffff:10.0.0.1]/",
            "http://[::ffff:192.168.1.1]/",
            "http://[64:ff9b::7f00:1]/",
            "http://[64:ff9b::a00:1]/",
            "http://[2002:7f00:1::]/",
            "http://[2002:c0a8:101::1]/",
        ] {
            assert_eq!(verdict(raw), Err(Refusal::PrivateAddress), "{raw}");
        }
    }

    #[test]
    fn reserved_and_embedded_forms_are_refused_and_their_neighbours_are_not() {
        for raw in [
            "http://192.88.99.1/",
            "http://192.88.99.255/",
            "http://[3fff::1]/",
            "http://[3fff:fff:ffff::1]/",
            "http://[64:ff9b:1::1]/",
            "http://[64:ff9b:1:ffff::1]/",
            // SIIT carries an IPv4 address after `::ffff:0:`.
            "http://[::ffff:0:7f00:1]/",
            "http://[::ffff:0:a00:1]/",
            "http://[::ffff:0:192.168.1.1]/",
        ] {
            assert_eq!(verdict(raw), Err(Refusal::PrivateAddress), "{raw}");
        }
        for raw in [
            "https://192.88.98.1/",
            "https://192.88.100.1/",
            "https://[3ffe::1]/",
            "https://[3fff:1000::1]/",
            "https://[64:ff9b:2::1]/",
            "https://[::ffff:0:808:808]/",
        ] {
            assert_eq!(verdict(raw), Ok(()), "{raw}");
        }
    }

    #[test]
    fn local_names_are_refused() {
        for raw in [
            "http://wiki.corp/",
            "http://nas.home/",
            "http://db.private/",
            "http://A.B.CORP./",
            "http://corp/",
            "http://router/",
            "http://intranet/",
            "http://printer.local/",
            "http://nas.localdomain/",
            "http://service.internal/",
            "http://wiki.intranet/",
            "http://host.lan/",
            "http://x.home.arpa/",
            "http://HOST.LAN./",
        ] {
            assert_eq!(verdict(raw), Err(Refusal::LocalName), "{raw}");
        }
    }

    #[test]
    fn the_dashboards_own_port_is_refused_for_every_host() {
        assert_eq!(
            verdict("https://example.com:49015/"),
            Err(Refusal::DashboardPort)
        );
        assert_eq!(
            verdict("http://example.com:49015/"),
            Err(Refusal::DashboardPort)
        );
        assert_eq!(verdict("https://example.com:49016/"), Ok(()));
        // The default port is the dashboard's when the dashboard runs on it.
        let on_default = Url::parse("http://127.0.0.1:80/").unwrap();
        let url = Url::parse("http://example.com/").unwrap();
        assert_eq!(check(&url, Some(&on_default)), Err(Refusal::DashboardPort));
        // With no pinned dashboard the port rule has nothing to compare.
        assert_eq!(check(&Url::parse("https://example.com:49015/").unwrap(), None), Ok(()));
    }

    #[test]
    fn parse_judges_the_text_it_is_given() {
        let url = parse(" https://example.com/a ", Some(&pin())).unwrap();
        assert_eq!(url.as_str(), "https://example.com/a");
        // Text that is no URL is told apart from a URL of a refused kind.
        assert_eq!(parse("not a url", None), Err(Refusal::Invalid));
        assert_eq!(parse("", None), Err(Refusal::Invalid));
        assert_eq!(parse("mailto:a@example.com", None), Err(Refusal::Scheme));
        assert_eq!(parse("tel:+8212345678", None), Err(Refusal::Scheme));
        assert_eq!(parse("myapp://open", None), Err(Refusal::Scheme));
        assert_eq!(parse("http://localhost/", None), Err(Refusal::LocalName));
        let long = format!("https://example.com/{}", "a".repeat(MAX_URL));
        assert_eq!(parse(&long, None), Err(Refusal::TooLong));
    }

    #[test]
    fn refusal_codes_are_stable_words() {
        for (refusal, code) in [
            (Refusal::Invalid, "invalid"),
            (Refusal::Scheme, "scheme"),
            (Refusal::Credentials, "credentials"),
            (Refusal::NoHost, "no_host"),
            (Refusal::LocalName, "local_name"),
            (Refusal::PrivateAddress, "private_address"),
            (Refusal::DashboardPort, "dashboard_port"),
            (Refusal::TooLong, "too_long"),
        ] {
            assert_eq!(refusal.code(), code);
        }
    }
}
