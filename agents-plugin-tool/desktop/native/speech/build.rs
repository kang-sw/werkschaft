fn main() {
    // napi-build emits the per-target link arguments a Node addon needs
    // (e.g. `-undefined dynamic_lookup` for the macOS cdylib).
    #[cfg(feature = "napi")]
    napi_build::setup();
}
