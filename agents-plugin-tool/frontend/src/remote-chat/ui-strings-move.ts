/** English table for moving a per-host relay host onto the account relay; Korean source strings are the keys. */
export const moveEnglish: Record<string, string> = {
  "이 PC는 이전할 개별 릴레이가 없거나 이미 계정 릴레이를 사용 중입니다.": "This PC has no per-host relay to move, or it already uses an account relay.",
  "릴레이 URL이 올바르지 않습니다. https:// 로 시작하는 계정 릴레이 주소를 입력하세요.": "The relay URL is not valid. Enter an account relay address starting with https://.",
  "계정 릴레이 URL": "Account relay URL",
  "이 서버 이름 (선택)": "Name for this server (optional)",
  "계정 릴레이로 이동": "Move to account relay",
  "이 PC는 지금 서버 전용 릴레이를 쓰고 있습니다. 계정 릴레이로 이동하면 페어링된 휴대폰이 자동으로 옮겨지고, 오래된 앱은 기존 릴레이를 삭제할 때까지 그대로 동작합니다. 먼저 이미 승인된 서버에서 이 PC의 참여를 승인해야 합니다.":
    "This PC currently uses its own per-host relay. After moving to an account relay, paired phones are moved automatically, and older apps keep working through the old relay until you delete it. An already-approved server must first approve this PC joining.",
  "아직 이동하지 않은 기기": "Devices not moved yet",
  "기존 릴레이 삭제 확인": "Confirm deleting the old relay",
  "취소": "Cancel",
  "기존 릴레이를 삭제하면 아래 기기는 연결이 끊기며 다시 페어링해야 합니다. 되돌릴 수 없습니다.": "Deleting the old relay disconnects the devices below; they must be paired again. This cannot be undone.",
  "기존 릴레이 삭제": "Delete old relay",
  "기존 릴레이를 삭제했습니다. 아래 기기는 다시 페어링해야 합니다.": "The old relay was deleted. The devices below must be paired again.",
  "릴레이 이동 진행 중": "Relay move in progress",
  "아직 이동하지 않은 기기는 기존 릴레이로 계속 동작합니다. 기존 릴레이는 직접 삭제할 때까지 유지됩니다.": "Devices that have not moved keep working through the old relay. The old relay stays until you delete it.",
  "기존 릴레이": "Old relay",
  "이 기기들은 이동할 때까지 기존 릴레이로 계속 연결됩니다.": "These devices stay connected through the old relay until they move.",
  "모든 기기가 이동했습니다. 기존 릴레이를 삭제해도 다시 페어링할 기기가 없습니다.": "Every device has moved. Deleting the old relay leaves no device to pair again.",
};
