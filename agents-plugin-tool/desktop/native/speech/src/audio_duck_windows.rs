//! WASAPI endpoint volume; COM interfaces never outlive the calling apartment.
use crate::audio_duck::{AudioDuckBackend, DuckError, OutputState};
use std::ptr;
use windows::{
    core::{HRESULT, PCWSTR, PWSTR},
    Win32::{
        Media::Audio::{
            eConsole, eMultimedia, eRender, Endpoints::IAudioEndpointVolume, IMMDevice,
            IMMDeviceEnumerator, MMDeviceEnumerator, DEVICE_STATE_ACTIVE,
        },
        System::Com::{
            CoCreateInstance, CoInitializeEx, CoTaskMemFree, CoUninitialize, CLSCTX_ALL,
            COINIT_APARTMENTTHREADED,
        },
    },
};

struct Apartment(bool);
impl Apartment {
    fn enter() -> Result<Self, DuckError> {
        let status = unsafe { CoInitializeEx(None, COINIT_APARTMENTTHREADED) };
        if status.is_ok() {
            Ok(Self(true))
        } else if status == HRESULT(0x8001_0106_u32 as i32) {
            Ok(Self(false))
        } else {
            Err(DuckError::Unavailable)
        }
    }
}
impl Drop for Apartment {
    fn drop(&mut self) {
        if self.0 {
            unsafe { CoUninitialize() };
        }
    }
}
struct EndpointId(PWSTR);
impl Drop for EndpointId {
    fn drop(&mut self) {
        unsafe { CoTaskMemFree(Some(self.0 .0.cast())) };
    }
}
fn enumerator() -> Result<IMMDeviceEnumerator, DuckError> {
    unsafe {
        CoCreateInstance(&MMDeviceEnumerator, None, CLSCTX_ALL).map_err(|_| DuckError::Unavailable)
    }
}
fn device(enumerator: &IMMDeviceEnumerator, id: &str) -> Result<IMMDevice, DuckError> {
    let wide: Vec<u16> = id.encode_utf16().chain(Some(0)).collect();
    unsafe {
        enumerator
            .GetDevice(PCWSTR(wide.as_ptr()))
            .map_err(|_| DuckError::Unavailable)
    }
}
fn endpoint(device: &IMMDevice) -> Result<IAudioEndpointVolume, DuckError> {
    unsafe {
        if device.GetState().map_err(|_| DuckError::Unavailable)? != DEVICE_STATE_ACTIVE {
            return Err(DuckError::Unavailable);
        }
        device
            .Activate(CLSCTX_ALL, None)
            .map_err(|_| DuckError::Unavailable)
    }
}
fn snapshot(device: &IMMDevice, device_id: String) -> Option<OutputState> {
    let volume = endpoint(device).ok()?;
    unsafe {
        Some(OutputState {
            device_id,
            volume: volume.GetMasterVolumeLevelScalar().ok()?,
            muted: volume.GetMute().ok()?.as_bool(),
            volume_settable: true,
            mute_settable: true,
        })
    }
}

pub struct WinAudioDuckBackend;
impl AudioDuckBackend for WinAudioDuckBackend {
    fn default_output(&self) -> Option<OutputState> {
        let _apartment = Apartment::enter().ok()?;
        let enumerator = enumerator().ok()?;
        unsafe {
            let device = enumerator
                .GetDefaultAudioEndpoint(eRender, eConsole)
                .or_else(|_| enumerator.GetDefaultAudioEndpoint(eRender, eMultimedia))
                .ok()?;
            let raw = EndpointId(device.GetId().ok()?);
            let id = raw.0.to_string().ok()?;
            snapshot(&device, id)
        }
    }
    fn output(&self, device_id: &str) -> Option<OutputState> {
        let _apartment = Apartment::enter().ok()?;
        let device = device(&enumerator().ok()?, device_id).ok()?;
        snapshot(&device, device_id.to_owned())
    }
    fn set_volume(&self, device_id: &str, volume: f32) -> Result<(), DuckError> {
        let _apartment = Apartment::enter()?;
        let device = device(&enumerator()?, device_id)?;
        unsafe {
            endpoint(&device)?
                .SetMasterVolumeLevelScalar(volume, ptr::null())
                .map_err(|_| DuckError::Unavailable)
        }
    }
    fn set_muted(&self, device_id: &str, muted: bool) -> Result<(), DuckError> {
        let _apartment = Apartment::enter()?;
        let device = device(&enumerator()?, device_id)?;
        unsafe {
            endpoint(&device)?
                .SetMute(muted, ptr::null())
                .map_err(|_| DuckError::Unavailable)
        }
    }
}
