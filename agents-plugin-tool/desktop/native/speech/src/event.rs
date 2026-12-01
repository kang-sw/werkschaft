//! The event vocabulary shared with `electron/speech-loader.cjs`, plus the
//! locale helpers both backends use. Ported from the Tauri `speech.rs`.

use serde::Serialize;

/// Upper bound for a BCP-47 locale tag (speech.rs `LOCALE_MAX`, mirrored by
/// speech-loader.cjs / speech-forward.cjs).
pub const LOCALE_MAX: usize = 35;

/// One event for the dashboard. Serialized with serde tag `"type"` in
/// snake_case and absent optional fields omitted, which is exactly the
/// `detail` shape speech-loader.cjs documents and `normalizeEvent` accepts.
#[derive(Debug, Clone, PartialEq, Eq, Serialize)]
#[serde(tag = "type", rename_all = "snake_case")]
pub enum SpeechEvent {
    Ready {
        available: bool,
        on_device: bool,
        #[serde(skip_serializing_if = "Option::is_none")]
        locale: Option<String>,
        #[serde(skip_serializing_if = "Option::is_none")]
        code: Option<String>,
        #[serde(skip_serializing_if = "Option::is_none")]
        reason: Option<String>,
    },
    Partial {
        text: String,
    },
    Final {
        text: String,
    },
    Error {
        code: String,
        #[serde(skip_serializing_if = "Option::is_none")]
        reason: Option<String>,
    },
    Hidden {
        #[serde(skip_serializing_if = "Option::is_none")]
        reason: Option<String>,
    },
}

impl SpeechEvent {
    pub fn error(code: impl Into<String>, reason: impl Into<String>) -> Self {
        SpeechEvent::Error {
            code: code.into(),
            reason: Some(reason.into()),
        }
    }

    /// The JSON value handed to the JavaScript callback.
    pub fn to_json(&self) -> serde_json::Value {
        // Serializing this enum cannot fail (plain strings and bools only).
        serde_json::to_value(self).unwrap_or(serde_json::Value::Null)
    }
}

/// Sanitizes an optional BCP-47 locale tag. Returns `Some(None)` when omitted
/// or empty, `Some(Some(tag))` when valid, and `None` when malformed (the
/// command is then dropped). speech-loader.cjs already sanitizes the same
/// way; the addon re-checks so a direct caller cannot pass arbitrary strings
/// into `NSLocale` / `Windows.Globalization.Language`.
pub fn sanitize_locale(raw: Option<&str>) -> Option<Option<String>> {
    let Some(raw) = raw else {
        return Some(None);
    };
    let trimmed = raw.trim();
    if trimmed.is_empty() {
        return Some(None);
    }
    if trimmed.len() > LOCALE_MAX {
        return None;
    }
    if !trimmed
        .bytes()
        .all(|b| b.is_ascii_alphanumeric() || b == b'-' || b == b'_')
    {
        return None;
    }
    Some(Some(trimmed.replace('_', "-")))
}

/// Matches a requested BCP-47 locale tag against a list of supported tags
/// (case-insensitive exact match, then primary language subtag fallback).
#[cfg_attr(not(any(windows, test)), allow(dead_code))]
pub fn match_supported_locale<'a>(requested: &str, supported: &'a [String]) -> Option<&'a str> {
    let req = requested.trim().replace('_', "-").to_ascii_lowercase();
    if req.is_empty() {
        return None;
    }
    if let Some(exact) = supported
        .iter()
        .find(|tag| tag.replace('_', "-").to_ascii_lowercase() == req)
    {
        return Some(exact.as_str());
    }
    let primary = req.split('-').next().unwrap_or("");
    if primary.is_empty() {
        return None;
    }
    supported
        .iter()
        .find(|tag| {
            tag.replace('_', "-")
                .to_ascii_lowercase()
                .split('-')
                .next()
                == Some(primary)
        })
        .map(String::as_str)
}
