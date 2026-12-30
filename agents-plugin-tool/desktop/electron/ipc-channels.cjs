'use strict';
// IPC channel names between the dashboard preload and the main process. The
// sandboxed preload cannot require this file, so preload.cjs repeats the
// names; test/preload.test.cjs asserts the two lists stay equal.
const DASHBOARD = Object.freeze({
  TITLEBAR_ANCHOR: 'ws:titlebar:anchor',
  TITLEBAR_THEME: 'ws:titlebar:theme',
  TITLEBAR_REPORT: 'ws:titlebar:report',
  TITLEBAR_POPUP: 'ws:titlebar:popup',
  TITLEBAR_COMMAND: 'ws:titlebar:command',
  TITLEBAR_STATE: 'ws:titlebar:state',

  TRACE_STATE: 'ws:trace:state',
  TRACE_TOGGLE: 'ws:trace:toggle',
  TRACE_CHANGED: 'ws:trace:changed',
  DUMP_COPY: 'ws:dump:copy',
  FRONTEND_BREADCRUMBS: 'ws:frontend:breadcrumbs',
  COMPANION_SHORTCUT: 'ws:companion-shortcut',
  CARD_RELOAD: 'ws:card-reload', // main -> page: no payload
  INIT: 'ws:init', // sendSync -> null | { origin, caps, update: { channel, phase } }
  FOLDER_PICK: 'ws:folder:pick', // invoke -> { canceled, path? }
  WEBCARD_ADMIT: 'ws:webcard:admit', // invoke { id, origin } -> boolean
  WEBCARD_REVOKE: 'ws:webcard:revoke', // invoke { id, origin } -> boolean
  BROWSER: 'ws:browser', // send { op, ...fields }
  BROWSER_STATE: 'ws:browser-state', // main -> page: state
  NOTIFY_CLICK: 'ws:notify-click',
  NOTIFY_CLEAR_ATTENTION: 'ws:notify-clear-attention',
  NOTIFY: 'ws:notify', // invoke { title, body, tag } -> boolean
  CAMERA_READY: 'ws:window-camera:ready',
  CAMERA_LIST: 'ws:window-camera:list',
  CAMERA_ARM: 'ws:window-camera:arm',
  CAMERA_CAPTURE: 'ws:window-camera:capture', // invoke { id, target } -> boolean
  CAMERA_CANCEL: 'ws:window-camera:cancel',
  CAMERA_COLLECT: 'ws:window-camera:collect',
  CAMERA_PREPARED: 'ws:window-camera:prepared',
  CAMERA_RESULT: 'ws:window-camera:result',
  CAMERA_EVENT: 'ws:window-camera:event',
  CAMERA_COPY: 'ws:window-camera:copy', // invoke { png, text? } -> { ok } | { ok: false, code }
  CAPTURE: 'ws:capture', // invoke request -> result
  DRAG: 'ws:drag', // invoke request -> result
  THEME: 'ws:theme', // send theme payload
  AUDIO_DUCK: 'ws:audio-duck',
  MEETING_RECORDING: 'ws:meeting-recording',
  SPEECH: 'ws:speech', // invoke { op, ...fields } -> result
  SPEECH_EVENT: 'ws:speech-event', // main -> page: event
  UPDATE: 'ws:update', // send command
  UPDATE_STATUS: 'ws:update-status', // main -> page: status
  UPDATE_NOTICE_READY: 'ws:update-notice:ready', // send: this document has a status subscriber
  UPDATE_NOTICE: 'ws:update-notice', // main -> subscribed page: { id, status }
  UPDATE_NOTICE_ACK: 'ws:update-notice:ack', // send id: the subscriber has run
  DASHBOARD_READY: 'ws:dashboard-ready', // send: the dashboard document has loaded
  RUNTIME_STATE: 'ws:runtime-update:state', // invoke -> RuntimeUpdateState
  RUNTIME_APPLY: 'ws:runtime-update:apply', // invoke -> { ok, error? }
  RUNTIME_DISMISS: 'ws:runtime-update:dismiss', // send
  RUNTIME_CHANGED: 'ws:runtime-update:changed', // main -> page: RuntimeUpdateState
  LOGIN_COPY: 'ws:login:copy', // invoke -> boolean
  DAEMON_INFO: 'ws:daemon:info', // invoke -> { version, source }
  DAEMON_REPLACE: 'ws:daemon:replace', // invoke -> { ok, error? }
});

module.exports = { DASHBOARD };
