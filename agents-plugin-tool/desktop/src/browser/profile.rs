// The browser children's own cookie and login store (decision (1726)=a): a
// persistent profile that is never the dashboard's. The dashboard's webview
// holds the loopback login cookie of the daemon, so a child that shared its
// store would hand that cookie to any page it visits.
//
// macOS: a `WKWebsiteDataStore` made from a fixed identifier (macOS 14 and
// later). wry quietly falls back to the DEFAULT store when the system is older
// or the identifier is missing, which is the dashboard's store, so an older
// system is refused here instead and no child opens.
//
// Windows: a data directory of its own, which gives the children their own
// WebView2 environment, process group and cookie jar. The dashboard's
// environment keeps Tauri's default folder; the two never share a user data
// folder, so their browser arguments need not match (WebView2 refuses a second
// environment on one folder with other arguments).

use std::path::Path;

use tauri::webview::WebviewBuilder;

/// The WebKit data store identifier of the isolated profile (a fixed UUID, so
/// logins persist across launches; its value is arbitrary and unrelated to
/// any other store).
#[cfg(any(target_os = "macos", test))]
const MAC_STORE: [u8; 16] = [
    0x7b, 0x3d, 0x21, 0x9a, 0x5c, 0x04, 0x4e, 0x6f, 0x8a, 0x1d, 0xc2, 0x57, 0x90, 0xe3, 0x4b, 0x16,
];
#[cfg(any(windows, test))]
const WINDOWS_FOLDER: &str = "browser-profile";
/// The first macOS release with `WKWebsiteDataStore(forIdentifier:)`.
#[cfg(any(target_os = "macos", test))]
const MAC_MIN_MAJOR: isize = 14;

#[derive(Debug, PartialEq, Eq)]
pub enum Unavailable {
    /// The system cannot give the children a store apart from the dashboard's.
    #[cfg_attr(not(target_os = "macos"), allow(dead_code))]
    OldSystem,
    /// The profile folder's parent could not be found (Windows).
    #[cfg_attr(not(windows), allow(dead_code))]
    NoDirectory,
}

impl Unavailable {
    pub fn code(&self) -> &'static str {
        match self {
            Unavailable::OldSystem => "needs_macos_14",
            Unavailable::NoDirectory => "profile_unavailable",
        }
    }
}

pub struct Profile {
    #[cfg(target_os = "macos")]
    store: [u8; 16],
    #[cfg(windows)]
    directory: std::path::PathBuf,
}

#[cfg(any(target_os = "macos", test))]
fn mac_supported(major: isize) -> bool {
    major >= MAC_MIN_MAJOR
}

/// The isolated profile's folder under the app's local data (Windows).
#[cfg(any(windows, test))]
fn windows_directory(local_data: &Path) -> std::path::PathBuf {
    local_data.join(WINDOWS_FOLDER)
}

#[cfg(target_os = "macos")]
pub fn resolve(_local_data: Option<&Path>) -> Result<Profile, Unavailable> {
    use objc2_foundation::NSProcessInfo;
    let major = NSProcessInfo::processInfo().operatingSystemVersion().majorVersion;
    if !mac_supported(major) {
        return Err(Unavailable::OldSystem);
    }
    Ok(Profile { store: MAC_STORE })
}

#[cfg(windows)]
pub fn resolve(local_data: Option<&Path>) -> Result<Profile, Unavailable> {
    let base = local_data.ok_or(Unavailable::NoDirectory)?;
    Ok(Profile {
        directory: windows_directory(base),
    })
}

impl Profile {
    /// Points `builder` at the isolated store.
    pub fn apply<R: tauri::Runtime>(&self, builder: WebviewBuilder<R>) -> WebviewBuilder<R> {
        #[cfg(target_os = "macos")]
        let builder = builder.data_store_identifier(self.store);
        #[cfg(windows)]
        let builder = builder.data_directory(self.directory.clone());
        builder
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn macos_before_14_has_no_isolated_store_and_is_refused() {
        assert!(!mac_supported(13));
        assert!(!mac_supported(12));
        assert!(mac_supported(14));
        assert!(mac_supported(26));
        assert_eq!(Unavailable::OldSystem.code(), "needs_macos_14");
    }

    #[test]
    fn the_macos_store_is_a_fixed_nonzero_identifier() {
        assert_ne!(MAC_STORE, [0; 16]);
        // Version 4, RFC 4122 variant: a well-formed UUID.
        assert_eq!(MAC_STORE[6] >> 4, 4);
        assert_eq!(MAC_STORE[8] >> 6, 0b10);
    }

    #[test]
    fn the_windows_profile_is_a_folder_apart_from_tauris_default() {
        let base = Path::new("C:/Users/u/AppData/Local/dev.werkschaft.desktop");
        let profile = windows_directory(base);
        assert_eq!(profile, base.join("browser-profile"));
        // Tauri's own environment for the dashboard lives in `EBWebView`.
        assert_ne!(profile, base.join("EBWebView"));
        assert!(!profile.starts_with(base.join("EBWebView")));
        assert_eq!(Unavailable::NoDirectory.code(), "profile_unavailable");
    }

    #[cfg(target_os = "macos")]
    #[test]
    fn this_machine_resolves_a_profile_when_it_is_macos_14_or_later() {
        let major = objc2_foundation::NSProcessInfo::processInfo()
            .operatingSystemVersion()
            .majorVersion;
        assert_eq!(resolve(None).is_ok(), mac_supported(major));
    }
}
