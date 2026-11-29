// The request messages the dashboard's top frame posts over the browser bridge
// (browser-bridge.js): a bounded set of operations on isolated browser
// children, each naming a child by an id the page chose. A message that does
// not parse exactly, or whose numbers are out of range, is dropped whole.

use serde::Deserialize;

use super::guard::MAX_URL;

pub const PREFIX: &str = "werkschaft:browser:";
/// The longest request message the bridge accepts, in bytes: an operation, an
/// id, a URL at its limit and four numbers.
pub const MAX_MESSAGE: usize = 4096;
const MAX_ID: usize = 64;
const MAX_OFFSET: f64 = 100_000.0;
const MAX_EXTENT: f64 = 20_000.0;

/// A child's rectangle in the dashboard page's CSS pixels, from the top-left
/// of its viewport (the page's coordinates, before the shell's zoom).
#[derive(Debug, Clone, Copy, PartialEq, Deserialize)]
#[serde(deny_unknown_fields)]
pub struct Bounds {
    pub x: f64,
    pub y: f64,
    pub w: f64,
    pub h: f64,
}

impl Bounds {
    fn valid(&self) -> bool {
        [self.x, self.y].iter().all(|v| v.abs() <= MAX_OFFSET)
            && [self.w, self.h]
                .iter()
                .all(|v| (0.0..=MAX_EXTENT).contains(v))
    }
}

#[derive(Debug, Clone, PartialEq, Deserialize)]
#[serde(tag = "op", rename_all = "camelCase", deny_unknown_fields)]
pub enum Request {
    Open {
        id: String,
        url: String,
        bounds: Bounds,
        #[serde(default = "shown")]
        visible: bool,
    },
    Navigate {
        id: String,
        url: String,
    },
    SetBounds {
        id: String,
        bounds: Bounds,
    },
    SetVisible {
        id: String,
        visible: bool,
    },
    GoBack {
        id: String,
    },
    GoForward {
        id: String,
    },
    Reload {
        id: String,
    },
    Close {
        id: String,
    },
}

fn shown() -> bool {
    true
}

impl Request {
    pub fn id(&self) -> &str {
        match self {
            Request::Open { id, .. }
            | Request::Navigate { id, .. }
            | Request::SetBounds { id, .. }
            | Request::SetVisible { id, .. }
            | Request::GoBack { id }
            | Request::GoForward { id }
            | Request::Reload { id }
            | Request::Close { id } => id,
        }
    }

    fn valid(&self) -> bool {
        let id = self.id();
        let id_ok = !id.is_empty()
            && id.len() <= MAX_ID
            && id
                .bytes()
                .all(|b| b.is_ascii_alphanumeric() || b == b'-' || b == b'_');
        let bounds_ok = match self {
            Request::Open { bounds, .. } | Request::SetBounds { bounds, .. } => bounds.valid(),
            _ => true,
        };
        let url_ok = match self {
            Request::Open { url, .. } | Request::Navigate { url, .. } => url.len() <= MAX_URL,
            _ => true,
        };
        id_ok && bounds_ok && url_ok
    }
}

pub fn parse(message: &str) -> Option<Request> {
    if message.len() > MAX_MESSAGE {
        return None;
    }
    let request: Request = serde_json::from_str(message.strip_prefix(PREFIX)?).ok()?;
    request.valid().then_some(request)
}

#[cfg(test)]
mod tests {
    use super::*;
    use serde_json::json;

    fn message(payload: serde_json::Value) -> String {
        format!("{PREFIX}{payload}")
    }

    fn bounds() -> serde_json::Value {
        json!({ "x": 10.5, "y": 20, "w": 640, "h": 480 })
    }

    #[test]
    fn every_operation_parses() {
        let open = parse(&message(
            json!({ "op": "open", "id": "c1", "url": "https://example.com/", "bounds": bounds() }),
        ));
        assert_eq!(
            open,
            Some(Request::Open {
                id: "c1".into(),
                url: "https://example.com/".into(),
                bounds: Bounds { x: 10.5, y: 20.0, w: 640.0, h: 480.0 },
                visible: true,
            })
        );
        let hidden = parse(&message(
            json!({ "op": "open", "id": "c1", "url": "https://a.test/", "bounds": bounds(), "visible": false }),
        ));
        assert!(matches!(hidden, Some(Request::Open { visible: false, .. })));
        for (payload, want) in [
            (json!({ "op": "navigate", "id": "a_b-9", "url": "https://x.test/" }), "navigate"),
            (json!({ "op": "setBounds", "id": "c1", "bounds": bounds() }), "setBounds"),
            (json!({ "op": "setVisible", "id": "c1", "visible": false }), "setVisible"),
            (json!({ "op": "goBack", "id": "c1" }), "goBack"),
            (json!({ "op": "goForward", "id": "c1" }), "goForward"),
            (json!({ "op": "reload", "id": "c1" }), "reload"),
            (json!({ "op": "close", "id": "c1" }), "close"),
        ] {
            let request = parse(&message(payload)).unwrap_or_else(|| panic!("{want}"));
            assert!(!request.id().is_empty());
        }
    }

    #[test]
    fn malformed_unknown_or_oversized_messages_are_dropped() {
        let long_id = "a".repeat(MAX_ID + 1);
        let long_url = format!("https://example.com/{}", "a".repeat(MAX_URL));
        for bad in [
            message(json!({ "op": "open", "id": "c1" })),
            message(json!({ "op": "evaluate", "id": "c1", "script": "1" })),
            message(json!({ "op": "close", "id": "c1", "extra": true })),
            message(json!({ "op": "close" })),
            message(json!({ "op": "close", "id": "" })),
            message(json!({ "op": "close", "id": "has space" })),
            message(json!({ "op": "close", "id": "a/b" })),
            message(json!({ "op": "close", "id": long_id })),
            message(json!({ "op": "close", "id": 5 })),
            message(json!({ "op": "setVisible", "id": "c1", "visible": "yes" })),
            message(json!({ "op": "navigate", "id": "c1", "url": long_url })),
            message(json!({ "op": "setBounds", "id": "c1", "bounds": { "x": 0, "y": 0, "w": -1, "h": 5 } })),
            message(json!({ "op": "setBounds", "id": "c1", "bounds": { "x": 1e9, "y": 0, "w": 5, "h": 5 } })),
            message(json!({ "op": "setBounds", "id": "c1", "bounds": { "x": 0, "y": 0, "w": 99999, "h": 5 } })),
            message(json!({ "op": "setBounds", "id": "c1", "bounds": { "x": 0, "y": 0, "w": 5, "h": 5, "z": 1 } })),
            "werkschaft:capture:{\"op\":\"close\",\"id\":\"c1\"}".to_owned(),
            format!("{PREFIX}not json"),
            format!("{PREFIX}{{\"op\":\"close\",\"id\":\"c1\"}}{}", " ".repeat(MAX_MESSAGE)),
        ] {
            assert_eq!(parse(&bad), None, "{bad:.90}");
        }
        // JSON has no NaN or infinity; a null extent fails the numeric type.
        let nan = format!("{PREFIX}{{\"op\":\"setBounds\",\"id\":\"c1\",\"bounds\":{{\"x\":0,\"y\":0,\"w\":null,\"h\":5}}}}");
        assert_eq!(parse(&nan), None);
    }
}
