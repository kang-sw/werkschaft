// Portable API boundary: fixtures, validation and file reads are separate from the view.
const state = { scene: 'rome', time: 'day', style: .78, autoRide: true, elevation: .26, angle: 'vista', parallax: true, companion: false, docked: false };
const scenes = [
 { id: 'rome', title: 'Between<br>centuries.', location: 'ITALY · 41°53′ N 12°29′ E', description: 'A quiet ascent through the heart of Rome.<br>Let the world unfold around you.', subtitle: 'THE COLOSSEUM · PANORAMIC LIFT', number: '02', name: 'Colosseum' },
 { id: 'lake', title: 'Where the<br>light stays.', location: 'CANADA · 51°19′ N 116°11′ W', description: 'Glacial water. A thousand shades of stillness.<br>A breath of the Canadian Rockies.', subtitle: 'MORAINE LAKE · ALPINE OUTLOOK', number: '01', name: 'Moraine Lake' }
];
export async function getWorlds() { return { data: { scenes, settings: { ...state } }, error: null }; }
export async function patchSettings(patch) {
 const enums = { scene: ['rome', 'lake'], time: ['day', 'golden', 'blue'], angle: ['vista', 'detail', 'up'] };
 for (const [key, value] of Object.entries(patch)) {
  if (!(key in state) || (enums[key] && !enums[key].includes(value))) return { data: null, error: { code: 'INVALID_SETTINGS', message: 'This environment setting is not available.' } };
  if (['elevation', 'style'].includes(key) && (!Number.isFinite(value) || value < 0 || value > 1)) return { data: null, error: { code: 'OUT_OF_RANGE', message: 'Choose a value between zero and one.' } };
  if (typeof state[key] === 'boolean' && typeof value !== 'boolean') return { data: null, error: { code: 'INVALID_TYPE', message: 'This setting requires a toggle.' } };
 }
 Object.assign(state, patch); return { data: { ...state }, error: null };
}
export async function readAvatar(file) {
 if (!file || !/\.vrm$/i.test(file.name)) return { data: null, error: { code: 'INVALID_AVATAR', message: 'Choose a local .vrm file.' } };
 if (file.size > 80 * 1024 * 1024) return { data: null, error: { code: 'AVATAR_TOO_LARGE', message: 'Choose a VRM smaller than 80 MiB.' } };
 try { return { data: { name: file.name, bytes: await file.arrayBuffer() }, error: null }; }
 catch { return { data: null, error: { code: 'READ_FAILED', message: 'The avatar could not be read. Please choose it again.' } }; }
}
