//! The Windows side of the explorer's native drag-out (drag.rs): an OLE
//! `DoDragDrop` over a `CF_HDROP` payload of real file paths.
//!
//! The payload is the `DROPFILES` list `drop_files_utf16` builds, the layout
//! the clipboard writer uses (fs_clipboard_windows.go): Explorer, Slack,
//! Discord, VS Code and any other drop target read it as a list of files. The
//! drop source allows `DROPEFFECT_COPY` only, so no target can ask for a move:
//! the workspace's files are never moved or deleted by a drop.
//!
//! `drag` blocks in OLE's modal loop until the button is released, so drag.rs
//! calls it from a main-thread task it queued after the WebView2 callback
//! returned, never from inside the callback.

use std::path::PathBuf;

use windows::{
    core::{implement, Error, Result as WinResult, BOOL, HRESULT},
    Win32::{
        Foundation::{
            GlobalFree, DATA_S_SAMEFORMATETC, DRAGDROP_S_CANCEL, DRAGDROP_S_DROP,
            DRAGDROP_S_USEDEFAULTCURSORS, DV_E_FORMATETC, E_NOTIMPL, E_OUTOFMEMORY, E_POINTER,
            OLE_E_ADVISENOTSUPPORTED, S_OK,
        },
        System::{
            Com::{
                IAdviseSink, IDataObject, IDataObject_Impl, IEnumFORMATETC, IEnumSTATDATA,
                DATADIR_GET, DVASPECT_CONTENT, FORMATETC, STGMEDIUM, TYMED_HGLOBAL,
            },
            Memory::{GlobalAlloc, GlobalLock, GlobalUnlock, GMEM_MOVEABLE},
            Ole::{
                DoDragDrop, IDropSource, IDropSource_Impl, OleInitialize, OleUninitialize,
                CF_HDROP, DROPEFFECT, DROPEFFECT_COPY, DROPEFFECT_NONE,
            },
            SystemServices::{MK_LBUTTON, MK_MBUTTON, MK_RBUTTON, MODIFIERKEYS_FLAGS},
        },
        UI::{
            Input::KeyboardAndMouse::{GetAsyncKeyState, VK_LBUTTON, VK_RBUTTON},
            Shell::SHCreateStdEnumFmtEtc,
        },
    },
};

use crate::drag::drop_files_utf16;

/// The one format the data object serves.
fn hdrop_format() -> FORMATETC {
    FORMATETC {
        cfFormat: CF_HDROP.0,
        ptd: std::ptr::null_mut(),
        dwAspect: DVASPECT_CONTENT.0,
        lindex: -1,
        tymed: TYMED_HGLOBAL.0 as u32,
    }
}

/// Whether a consumer's request is for the file list as global memory.
fn is_hdrop(request: &FORMATETC) -> bool {
    request.cfFormat == CF_HDROP.0
        && request.dwAspect == DVASPECT_CONTENT.0
        && request.lindex == -1
        && request.tymed & (TYMED_HGLOBAL.0 as u32) != 0
}

/// The drop source: copy is the only effect, the drag ends when every mouse
/// button is up (a drop) or Escape is pressed (a cancel).
#[implement(IDropSource)]
struct CopySource;

impl IDropSource_Impl for CopySource_Impl {
    fn QueryContinueDrag(&self, escape: BOOL, keys: MODIFIERKEYS_FLAGS) -> HRESULT {
        let buttons = MK_LBUTTON.0 | MK_RBUTTON.0 | MK_MBUTTON.0;
        if escape.as_bool() {
            DRAGDROP_S_CANCEL
        } else if keys.0 & buttons == 0 {
            DRAGDROP_S_DROP
        } else {
            S_OK
        }
    }

    fn GiveFeedback(&self, _: DROPEFFECT) -> HRESULT {
        DRAGDROP_S_USEDEFAULTCURSORS
    }
}

/// The data object: the file list, as `CF_HDROP` in global memory, and no
/// other format.
#[implement(IDataObject)]
struct FileList {
    payload: Vec<u8>,
}

impl IDataObject_Impl for FileList_Impl {
    fn GetData(&self, request: *const FORMATETC) -> WinResult<STGMEDIUM> {
        let request = unsafe { request.as_ref() }.ok_or(Error::from(E_POINTER))?;
        if !is_hdrop(request) {
            return Err(DV_E_FORMATETC.into());
        }
        unsafe { global_medium(&self.payload) }
    }

    fn GetDataHere(&self, _: *const FORMATETC, _: *mut STGMEDIUM) -> WinResult<()> {
        Err(E_NOTIMPL.into())
    }

    fn QueryGetData(&self, request: *const FORMATETC) -> HRESULT {
        match unsafe { request.as_ref() } {
            Some(request) if is_hdrop(request) => S_OK,
            Some(_) => DV_E_FORMATETC,
            None => E_POINTER,
        }
    }

    fn GetCanonicalFormatEtc(&self, _: *const FORMATETC, out: *mut FORMATETC) -> HRESULT {
        if let Some(out) = unsafe { out.as_mut() } {
            out.ptd = std::ptr::null_mut();
        }
        DATA_S_SAMEFORMATETC
    }

    fn SetData(&self, _: *const FORMATETC, _: *const STGMEDIUM, _: BOOL) -> WinResult<()> {
        Err(E_NOTIMPL.into())
    }

    fn EnumFormatEtc(&self, direction: u32) -> WinResult<IEnumFORMATETC> {
        if direction != DATADIR_GET.0 as u32 {
            return Err(E_NOTIMPL.into());
        }
        unsafe { SHCreateStdEnumFmtEtc(&[hdrop_format()]) }
    }

    fn DAdvise(
        &self,
        _: *const FORMATETC,
        _: u32,
        _: windows::core::Ref<IAdviseSink>,
    ) -> WinResult<u32> {
        Err(OLE_E_ADVISENOTSUPPORTED.into())
    }

    fn DUnadvise(&self, _: u32) -> WinResult<()> {
        Err(OLE_E_ADVISENOTSUPPORTED.into())
    }

    fn EnumDAdvise(&self) -> WinResult<IEnumSTATDATA> {
        Err(OLE_E_ADVISENOTSUPPORTED.into())
    }
}

/// A new movable global block holding `bytes`, as a medium the consumer owns
/// and releases (`ReleaseStgMedium`).
unsafe fn global_medium(bytes: &[u8]) -> WinResult<STGMEDIUM> {
    let handle = GlobalAlloc(GMEM_MOVEABLE, bytes.len())?;
    let block = GlobalLock(handle);
    if block.is_null() {
        let _ = GlobalFree(Some(handle));
        return Err(E_OUTOFMEMORY.into());
    }
    std::ptr::copy_nonoverlapping(bytes.as_ptr(), block.cast::<u8>(), bytes.len());
    let _ = GlobalUnlock(handle);
    let mut medium = STGMEDIUM::default();
    medium.tymed = TYMED_HGLOBAL.0 as u32;
    medium.u.hGlobal = handle;
    Ok(medium)
}

/// Whether a mouse button is down now.
fn button_down() -> bool {
    [VK_LBUTTON, VK_RBUTTON]
        .iter()
        .any(|key| unsafe { GetAsyncKeyState(i32::from(key.0)) } < 0)
}

/// Runs the drag of `paths` (absolute, validated by the daemon) to its end:
/// `Ok` when a target took the files as a copy. Must run on the UI thread.
pub(crate) fn drag(paths: &[PathBuf]) -> Result<(), &'static str> {
    let text: Vec<String> = paths
        .iter()
        .map(|path| path.to_str().map(str::to_owned).ok_or("drag_unavailable"))
        .collect::<Result<_, _>>()?;
    // A drag begins with a button down; one released while the daemon answered
    // must not start a modal loop that has nothing to end it.
    if !button_down() {
        return Err("no_drag");
    }
    let initialized = unsafe { OleInitialize(None) }.is_ok();
    let data: IDataObject = FileList {
        payload: drop_files_utf16(&text),
    }
    .into();
    let source: IDropSource = CopySource.into();
    let mut effect = DROPEFFECT_NONE;
    let result = unsafe { DoDragDrop(&data, &source, DROPEFFECT_COPY, &mut effect) };
    if initialized {
        unsafe { OleUninitialize() };
    }
    if result == DRAGDROP_S_DROP && effect == DROPEFFECT_COPY {
        Ok(())
    } else if result == DRAGDROP_S_DROP || result == DRAGDROP_S_CANCEL {
        Err("not_dropped")
    } else {
        Err("drag_unavailable")
    }
}
