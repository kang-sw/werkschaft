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
 *                  src MUST be a same-origin './captions/<file>.vtt' path: tour.js
 *                  does not set `video.crossorigin`, and GitHub Release assets
 *                  omit Access-Control-Allow-Origin, so a track hosted there
 *                  never loads. kind is 'subtitles' or 'captions'.
 *
 * To publish: upload the MP4s to the release, then set each `src` to its
 * https://github.com/kang-sw/werkschaft/releases/download/<tag>/<file> URL.
 */
window.WS_MEDIA = {
  tour: {
    fallbackUrl: 'https://github.com/kang-sw/werkschaft/releases/latest',
    defaultLang: 'en',
    languages: [
      {
        key: 'en',
        label: 'English',
        htmlLang: 'en',
        src: 'https://github.com/kang-sw/werkschaft/releases/download/v0.57.1/werkschaft-tour-en.mp4',
        type: 'video/mp4',
        poster: './posters/werkschaft-tour-en.jpg',
        durationSec: 300,
        tracks: [
          { src: './captions/werkschaft-tour-en-en.vtt', srclang: 'en', label: 'English', kind: 'subtitles', default: true },
          { src: './captions/werkschaft-tour-en-ko.vtt', srclang: 'ko', label: '한국어', kind: 'subtitles', default: false },
          { src: './captions/werkschaft-tour-en-ja.vtt', srclang: 'ja', label: '日本語', kind: 'subtitles', default: false },
          { src: './captions/werkschaft-tour-en-zh-Hans.vtt', srclang: 'zh-Hans', label: '简体中文', kind: 'subtitles', default: false },
          { src: './captions/werkschaft-tour-en-zh-Hant.vtt', srclang: 'zh-Hant', label: '繁體中文', kind: 'subtitles', default: false },
          { src: './captions/werkschaft-tour-en-es.vtt', srclang: 'es', label: 'Español', kind: 'subtitles', default: false },
          { src: './captions/werkschaft-tour-en-fr.vtt', srclang: 'fr', label: 'Français', kind: 'subtitles', default: false },
          { src: './captions/werkschaft-tour-en-de.vtt', srclang: 'de', label: 'Deutsch', kind: 'subtitles', default: false },
          { src: './captions/werkschaft-tour-en-pt-BR.vtt', srclang: 'pt-BR', label: 'Português (Brasil)', kind: 'subtitles', default: false },
          { src: './captions/werkschaft-tour-en-ru.vtt', srclang: 'ru', label: 'Русский', kind: 'subtitles', default: false },
          { src: './captions/werkschaft-tour-en-it.vtt', srclang: 'it', label: 'Italiano', kind: 'subtitles', default: false }
        ]
      },
      {
        key: 'ko',
        label: '한국어',
        htmlLang: 'ko',
        src: 'https://github.com/kang-sw/werkschaft/releases/download/v0.57.2/werkschaft-tour-ko.mp4',
        type: 'video/mp4',
        poster: './posters/werkschaft-tour-ko.jpg',
        durationSec: 325,
        tracks: [
          { src: './captions/werkschaft-tour-ko-ko.vtt', srclang: 'ko', label: '한국어', kind: 'subtitles', default: true },
          { src: './captions/werkschaft-tour-ko-en.vtt', srclang: 'en', label: 'English', kind: 'subtitles', default: false }
        ]
      },
      {
        key: 'ja',
        label: '日本語',
        htmlLang: 'ja',
        src: 'https://github.com/kang-sw/werkschaft/releases/download/v0.57.1/werkschaft-tour-ja.mp4',
        type: 'video/mp4',
        poster: './posters/werkschaft-tour-ja.jpg',
        durationSec: 375,
        tracks: [
          { src: './captions/werkschaft-tour-ja-ja.vtt', srclang: 'ja', label: '日本語', kind: 'subtitles', default: true },
          { src: './captions/werkschaft-tour-ja-en.vtt', srclang: 'en', label: 'English', kind: 'subtitles', default: false }
        ]
      },
      {
        key: 'zh-Hans',
        label: '简体中文',
        htmlLang: 'zh-Hans',
        src: 'https://github.com/kang-sw/werkschaft/releases/download/v0.57.1/werkschaft-tour-zh-Hans.mp4',
        type: 'video/mp4',
        poster: './posters/werkschaft-tour-zh-Hans.jpg',
        durationSec: 322,
        tracks: [
          { src: './captions/werkschaft-tour-zh-Hans-zh-Hans.vtt', srclang: 'zh-Hans', label: '简体中文', kind: 'subtitles', default: true },
          { src: './captions/werkschaft-tour-zh-Hans-en.vtt', srclang: 'en', label: 'English', kind: 'subtitles', default: false }
        ]
      }
    ]
  }
};
