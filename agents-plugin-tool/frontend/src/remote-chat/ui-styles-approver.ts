export const approverCSS = `
.rc-acct-subjects,.rc-acct-approver-list,.rc-acct-account {display:flex;flex-direction:column;gap:8px}
.rc-acct-subjects [hidden],.rc-pair-scope[hidden],.rc-pair-scope [hidden] {display:none!important}
.rc-acct-account {padding:10px 12px;border-radius:10px;background:var(--wb-surface-2)}
.rc-acct-account .rc-acct-subject,.rc-acct-account .rc-acct-enrollment {background:var(--wb-surface-1)}
.rc-acct-account-head {display:flex;align-items:center;gap:8px;flex-wrap:wrap;font-size:13px}
.rc-acct-account-head .rc-serve-meta {margin-left:auto;overflow-wrap:anywhere}
.rc-acct-subject .rc-acct-revoke-btn,.rc-acct-subject .rc-acct-recertify-btn {margin-left:auto;border:0;padding:3px 10px;font-size:11.5px;border-radius:7px}
.rc-acct-subject .rc-acct-revoke-btn {color:var(--wb-fail);background:transparent}
.rc-acct-subject .rc-acct-revoke-btn:hover:not(:disabled),.rc-acct-subject .rc-acct-revoke-btn:focus-visible {background:color-mix(in srgb,var(--wb-fail) 12%,transparent)}
.rc-acct-subject .rc-acct-revoke-btn + .rc-acct-recertify-btn {margin-left:0}
.rc-acct-panel {display:flex;flex-direction:column;gap:8px;padding:10px;border-radius:10px;background:var(--wb-surface-2)}
.rc-acct-revoke-title {font-size:13px}
.rc-acct-choice {display:flex;align-items:flex-start;gap:8px;padding:6px 8px;border-radius:7px;cursor:pointer;font-size:12.5px}
.rc-acct-choice:hover {background:color-mix(in srgb,var(--wb-fg) 6%,transparent)}
.rc-acct-choice > span {display:flex;flex-direction:column;gap:2px}
.rc-acct-choice input {margin-top:3px;accent-color:var(--wb-primary)}
.rc-acct-since {display:flex;flex-wrap:wrap;align-items:center;gap:8px}
.rc-acct-since .rc-acct-since-input {width:9em;border:0;background:var(--wb-well);font-family:var(--wb-mono);font-variant-numeric:tabular-nums}
.rc-acct-since .rc-acct-since-input:focus-visible {outline:1.5px solid var(--wb-primary)}
.rc-acct-since .rc-acct-hint {flex-basis:100%}
.rc-acct-affected {display:flex;flex-direction:column;gap:6px}
.rc-acct-inline-error {margin:0;font-size:12px;line-height:1.45;color:var(--wb-fail);overflow-wrap:anywhere}
.rc-acct-inline-error:empty {display:none}
.rc-acct-recertify-row .rc-acct-inline-error {flex-basis:100%}
.rc-pair-scope {display:flex;flex-direction:column;gap:4px;padding:8px 10px;border-radius:10px;background:var(--wb-surface-2)}
.rc-pair-scope .rc-acct-grant-label {padding:4px 8px}
.rc-pair-effective,.rc-pair-error {margin:0}
.rc-enroll-banner {flex:none;display:flex;flex-direction:column;align-items:flex-start;gap:6px;padding:10px 12px;border-radius:12px;background:color-mix(in srgb,var(--wb-primary) 11%,var(--wb-surface-1));color:var(--wb-fg)}
.rc-enroll-title {font-size:12.5px}
.rc-enroll-hint,.rc-enroll-status {margin:0;font-size:11.5px;line-height:1.45;color:var(--wb-muted-fg);overflow-wrap:anywhere}
.rc-enroll-status:empty {display:none}
.rc-enroll-banner[data-state="error"] .rc-enroll-status {color:var(--wb-fail)}
`;
