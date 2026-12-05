//! CoreAudio HAL calls only: no AHS, processes, audio capture, or disk I/O.
use std::{ffi::c_void, mem::size_of, ptr};

use crate::audio_duck::{AudioDuckBackend, DuckError, OutputState};

// AudioHardware{,Base}.h and AudioToolbox/AudioHardwareService.h.
// Modern HAL exposes 'vmvc' directly (verified with AudioObjectHasProperty
// and GetPropertyData); the deprecated AHS entry points are unnecessary.
#[repr(C)]
struct AudioObjectPropertyAddress {
    selector: u32,
    scope: u32,
    element: u32,
}
const GLOBAL: u32 = u32::from_be_bytes(*b"glob");
const OUTPUT: u32 = u32::from_be_bytes(*b"outp");
const VOLUME: u32 = u32::from_be_bytes(*b"vmvc");
const MUTE: u32 = u32::from_be_bytes(*b"mute");
const ALIVE: u32 = u32::from_be_bytes(*b"livn");
const UID: u32 = u32::from_be_bytes(*b"uid ");

#[link(name = "CoreAudio", kind = "framework")]
extern "C" {
    fn AudioObjectHasProperty(id: u32, address: *const AudioObjectPropertyAddress) -> u8;
    fn AudioObjectIsPropertySettable(
        id: u32,
        address: *const AudioObjectPropertyAddress,
        settable: *mut u8,
    ) -> i32;
    fn AudioObjectGetPropertyData(
        id: u32,
        address: *const AudioObjectPropertyAddress,
        qualifier_size: u32,
        qualifier: *const c_void,
        size: *mut u32,
        data: *mut c_void,
    ) -> i32;
    fn AudioObjectSetPropertyData(
        id: u32,
        address: *const AudioObjectPropertyAddress,
        qualifier_size: u32,
        qualifier: *const c_void,
        size: u32,
        data: *const c_void,
    ) -> i32;
}
#[link(name = "CoreFoundation", kind = "framework")]
extern "C" {
    fn CFStringGetLength(value: *const c_void) -> isize;
    fn CFStringGetCharacters(value: *const c_void, range: CFRange, buffer: *mut u16);
    fn CFRelease(value: *const c_void);
}
#[repr(C)]
struct CFRange {
    location: isize,
    length: isize,
}

fn address(selector: u32, scope: u32) -> AudioObjectPropertyAddress {
    AudioObjectPropertyAddress {
        selector,
        scope,
        element: 0,
    }
}
fn has(id: u32, selector: u32, scope: u32) -> bool {
    unsafe { AudioObjectHasProperty(id, &address(selector, scope)) != 0 }
}
fn settable(id: u32, selector: u32) -> bool {
    let mut writable = 0;
    has(id, selector, OUTPUT)
        && unsafe {
            AudioObjectIsPropertySettable(id, &address(selector, OUTPUT), &mut writable) == 0
                && writable != 0
        }
}
fn read<T: Default>(id: u32, selector: u32, scope: u32) -> Option<T> {
    let mut value = T::default();
    let mut size = size_of::<T>() as u32;
    let status = unsafe {
        AudioObjectGetPropertyData(
            id,
            &address(selector, scope),
            0,
            ptr::null(),
            &mut size,
            (&mut value as *mut T).cast(),
        )
    };
    (status == 0 && size == size_of::<T>() as u32).then_some(value)
}
fn uid(id: u32) -> Option<String> {
    let raw: *const c_void = read(id, UID, GLOBAL)?;
    if raw.is_null() {
        return None;
    }
    // kAudioDevicePropertyDeviceUID transfers a CFString reference to caller.
    unsafe {
        let length = CFStringGetLength(raw);
        let mut chars = vec![0; length as usize];
        CFStringGetCharacters(
            raw,
            CFRange {
                location: 0,
                length,
            },
            chars.as_mut_ptr(),
        );
        let result = String::from_utf16(&chars).ok();
        CFRelease(raw);
        result
    }
}
fn resolve(device_id: &str) -> Option<u32> {
    let (raw_id, saved_uid) = device_id.split_once(':')?;
    let id = raw_id.parse().ok()?;
    (read::<u32>(id, ALIVE, GLOBAL)? != 0 && uid(id)? == saved_uid).then_some(id)
}
fn output(id: u32, device_id: String) -> Option<OutputState> {
    Some(OutputState {
        device_id,
        volume: if has(id, VOLUME, OUTPUT) {
            read::<f32>(id, VOLUME, OUTPUT)?
        } else {
            0.0
        },
        muted: if has(id, MUTE, OUTPUT) {
            read::<u32>(id, MUTE, OUTPUT)? != 0
        } else {
            false
        },
        volume_settable: settable(id, VOLUME),
        mute_settable: settable(id, MUTE),
    })
}
fn write<T>(device_id: &str, selector: u32, value: T) -> Result<(), DuckError> {
    let id = resolve(device_id).ok_or(DuckError::Unavailable)?;
    if !settable(id, selector) {
        return Err(DuckError::Unavailable);
    }
    let status = unsafe {
        AudioObjectSetPropertyData(
            id,
            &address(selector, OUTPUT),
            0,
            ptr::null(),
            size_of::<T>() as u32,
            (&value as *const T).cast(),
        )
    };
    if status == 0 {
        Ok(())
    } else {
        Err(DuckError::Unavailable)
    }
}

pub struct MacAudioDuckBackend;
impl AudioDuckBackend for MacAudioDuckBackend {
    fn default_output(&self) -> Option<OutputState> {
        let id: u32 = read(1, u32::from_be_bytes(*b"dOut"), GLOBAL)?;
        if id == 0 || read::<u32>(id, ALIVE, GLOBAL)? == 0 {
            return None;
        }
        output(id, format!("{id}:{}", uid(id)?))
    }
    fn output(&self, device_id: &str) -> Option<OutputState> {
        output(resolve(device_id)?, device_id.to_owned())
    }
    fn set_volume(&self, device_id: &str, volume: f32) -> Result<(), DuckError> {
        write(device_id, VOLUME, volume)
    }
    fn set_muted(&self, device_id: &str, muted: bool) -> Result<(), DuckError> {
        write(device_id, MUTE, u32::from(muted))
    }
}
