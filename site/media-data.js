/* Werkschaft tour video manifest — hand-maintained, consumed by index.html.
 *
 * The rendered 1080p tour videos are GitHub Release assets; they are never
 * committed to git or GitHub Pages. Until a language's MP4 is uploaded, keep
 * its `src` null: the landing page then shows a placeholder that links to
 * `fallbackUrl` instead of an empty player.
 *
 * Contract (validated by the consumer; anything invalid renders the placeholder):
 *   tour.fallbackUrl   https URL shown while a video is pending or invalid.
 *   tour.defaultLang   language key selected when the page language has no entry.
 *   tour.languages[]   ordered switcher entries:
 *     key          'en' | 'ko' | 'ja' | 'zh-Hans' (stable switcher id)
 *     label        native-language button label
 *     htmlLang     BCP 47 tag for the button's lang attribute
 *     src          absolute https MP4 URL, or null while pending
 *     type         MIME type of src (default 'video/mp4')
 *     poster       absolute https or './'-relative image URL, or null
 *     durationSec  positive number of seconds, or null when unknown
 *     tracks[]     caption tracks: { src, srclang, label, kind, default }
 *                  src is './'-relative (same-origin) or absolute https; a
 *                  cross-origin track only loads when its host sends CORS
 *                  headers, so prefer same-origin VTT files under site/.
 *                  kind is 'subtitles' or 'captions'.
 *
 * To publish: upload the MP4s to the release, then set each `src` to its
 * https://github.com/kang-sw/werkschaft/releases/download/<tag>/<file> URL.
 */
window.WS_MEDIA = {
  tour: {
    fallbackUrl: 'https://github.com/kang-sw/werkschaft/releases/latest',
    defaultLang: 'en',
    languages: [
      { key: 'en', label: 'English', htmlLang: 'en', src: null, type: 'video/mp4', poster: null, durationSec: null, tracks: [] },
      { key: 'ko', label: '한국어', htmlLang: 'ko', src: null, type: 'video/mp4', poster: null, durationSec: null, tracks: [] },
      { key: 'ja', label: '日本語', htmlLang: 'ja', src: null, type: 'video/mp4', poster: null, durationSec: null, tracks: [] },
      { key: 'zh-Hans', label: '简体中文', htmlLang: 'zh-Hans', src: null, type: 'video/mp4', poster: null, durationSec: null, tracks: [] }
    ]
  }
};
