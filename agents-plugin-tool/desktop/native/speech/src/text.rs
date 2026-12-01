//! Text helpers for `SpeechAccumulator`, ported verbatim from the Tauri
//! shell's `desktop/src/speech.rs` (removed in Stage E1, dceacb0ed): Hangul
//! NFD -> NFC folding, token comparison that ignores boundary punctuation,
//! committed-prefix stripping, and the guarded "disjoint jump" detector that
//! tells an OS recognizer resetting its partial buffer after a pause apart
//! from ordinary in-place refinement.

/// Algorithmic Hangul Jamo (NFD) -> precomposed Hangul Syllable (NFC) normalizer.
pub(crate) fn normalize_hangul_nfc(s: &str) -> String {
    if s.is_ascii() {
        return s.to_owned();
    }
    let mut out: Vec<char> = Vec::with_capacity(s.chars().count());
    for c in s.chars() {
        let code = c as u32;
        if (0x1161..=0x1175).contains(&code) {
            if let Some(&prev) = out.last() {
                let p = prev as u32;
                if (0x1100..=0x1112).contains(&p) {
                    let l = p - 0x1100;
                    let v = code - 0x1161;
                    let lv = 0xAC00 + (l * 21 + v) * 28;
                    if let Some(ch) = char::from_u32(lv) {
                        *out.last_mut().unwrap() = ch;
                        continue;
                    }
                }
            }
        } else if (0x11A8..=0x11C2).contains(&code) {
            if let Some(&prev) = out.last() {
                let p = prev as u32;
                if (0xAC00..=0xD7A3).contains(&p) && (p - 0xAC00).is_multiple_of(28) {
                    let t = code - 0x11A8 + 1;
                    if let Some(ch) = char::from_u32(p + t) {
                        *out.last_mut().unwrap() = ch;
                        continue;
                    }
                }
            }
        }
        out.push(c);
    }
    out.into_iter().collect()
}

fn is_boundary_punct(c: char) -> bool {
    matches!(
        c,
        '.' | ','
            | '!'
            | '?'
            | ';'
            | ':'
            | '"'
            | '\''
            | '('
            | ')'
            | '['
            | ']'
            | '\u{3002}'
            | '\u{3001}'
            | '\u{FF0C}'
            | '\u{FF0E}'
            | '\u{FF01}'
            | '\u{FF1F}'
            | '\u{FF1A}'
            | '\u{FF1B}'
            | '\u{2026}'
            | '\u{300C}'
            | '\u{300D}'
            | '\u{300E}'
            | '\u{300F}'
            | '\u{201C}'
            | '\u{201D}'
            | '\u{2018}'
            | '\u{2019}'
    )
}

fn is_sep_punct_or_ws(c: char) -> bool {
    c.is_whitespace()
        || matches!(
            c,
            '.' | ','
                | '!'
                | '?'
                | ';'
                | ':'
                | '\u{3002}'
                | '\u{3001}'
                | '\u{FF0C}'
                | '\u{FF0E}'
                | '\u{FF01}'
                | '\u{FF1F}'
                | '\u{FF1A}'
                | '\u{FF1B}'
                | '\u{2026}'
        )
}

fn tokens_with_end(nfc: &str) -> Vec<(String, usize)> {
    let mut out = Vec::new();
    let mut start: Option<usize> = None;
    for (idx, ch) in nfc.char_indices() {
        if ch.is_whitespace() {
            if let Some(s) = start.take() {
                let norm = nfc[s..idx].trim_matches(is_boundary_punct).to_lowercase();
                if !norm.is_empty() {
                    out.push((norm, idx));
                }
            }
        } else if start.is_none() {
            start = Some(idx);
        }
    }
    if let Some(s) = start {
        let norm = nfc[s..].trim_matches(is_boundary_punct).to_lowercase();
        if !norm.is_empty() {
            out.push((norm, nfc.len()));
        }
    }
    out
}

fn advance_past_sep(s: &str, pos: usize) -> String {
    let rest = &s[pos..];
    rest.trim_start_matches(is_sep_punct_or_ws).to_owned()
}

// Trade-off: an identical single-word repetition right across a pause is treated
// as flicker re-emission rather than intentional duplicate dictation.
fn strip_committed_prefix(committed_joined: &str, raw_next: &str) -> Option<String> {
    let c_nfc = normalize_hangul_nfc(committed_joined);
    let c_trim = c_nfc.trim();
    if c_trim.is_empty() {
        return None;
    }
    let i_nfc = normalize_hangul_nfc(raw_next);
    let i_trim = i_nfc.trim_start();
    if i_trim.is_empty() {
        return None;
    }
    let c_tokens = tokens_with_end(c_trim);
    if c_tokens.is_empty() {
        return None;
    }
    let i_tokens = tokens_with_end(i_trim);
    if i_tokens.len() >= c_tokens.len()
        && i_tokens
            .iter()
            .zip(c_tokens.iter())
            .all(|(a, b)| a.0 == b.0)
    {
        return Some(advance_past_sep(i_trim, i_tokens[c_tokens.len() - 1].1));
    }
    let c_core = c_trim.trim_end_matches(is_sep_punct_or_ws);
    if !c_core.is_empty() && c_core != c_trim && i_trim.starts_with(c_trim) {
        return Some(advance_past_sep(i_trim, c_trim.len()));
    }
    if !c_core.is_empty() && i_trim.starts_with(c_core) {
        let after = &i_trim[c_core.len()..];
        if after.is_empty() || after.chars().next().is_some_and(is_sep_punct_or_ws) {
            return Some(advance_past_sep(i_trim, c_core.len()));
        }
    }
    None
}

pub(crate) fn strip_committed_segments_prefix(segments: &[String], raw_next: &str) -> Option<String> {
    for start in 0..segments.len() {
        let suffix = segments[start..].join(" ");
        if let Some(rest) = strip_committed_prefix(&suffix, raw_next) {
            return Some(rest);
        }
    }
    None
}

pub(crate) fn is_disjoint_jump(prev: &str, next: &str) -> bool {
    let prev_nfc = normalize_hangul_nfc(prev);
    let next_nfc = normalize_hangul_nfc(next);
    let prev_trim = prev_nfc.trim();
    let next_trim = next_nfc.trim();
    if prev_trim.is_empty() || next_trim.is_empty() {
        return false;
    }
    let prev_chars = prev_trim.chars().count();
    let next_chars = next_trim.chars().count();
    let prev_tokens = tokens_with_end(prev_trim);
    let next_tokens = tokens_with_end(next_trim);
    if prev_tokens.is_empty() || next_tokens.is_empty() {
        return false;
    }

    if prev_chars < 6 && prev_tokens.len() < 2 {
        return false;
    }
    if next_chars * 2 >= prev_chars {
        return false;
    }

    let prefix_len = prev_trim
        .chars()
        .zip(next_trim.chars())
        .take_while(|(a, b)| a.to_lowercase().eq(b.to_lowercase()))
        .count();
    if prefix_len >= 2 {
        return false;
    }

    let prev_lower = prev_trim.to_lowercase();
    let next_lower = next_trim.to_lowercase();
    if next_chars >= 3 && prev_lower.contains(&next_lower) {
        return false;
    }

    let mut prev_set: Vec<&str> = Vec::new();
    for (tok, _) in &prev_tokens {
        if !prev_set.contains(&tok.as_str()) {
            prev_set.push(tok.as_str());
        }
    }
    let mut next_set: Vec<&str> = Vec::new();
    for (tok, _) in &next_tokens {
        if !next_set.contains(&tok.as_str()) {
            next_set.push(tok.as_str());
        }
    }
    let shared = next_set.iter().filter(|t| prev_set.contains(*t)).count();
    if shared == 0 {
        return true;
    }
    if shared >= next_set.len() {
        return false;
    }
    let union = prev_set.len() + next_set.len() - shared;
    prefix_len == 0 && shared * 3 <= union
}
