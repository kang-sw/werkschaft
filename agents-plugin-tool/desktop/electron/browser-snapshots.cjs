'use strict';
// Still pictures of the isolated browser cards (browser-cards.cjs): the one
// readback of a shown card's page, and the bounded JPEG that stands in the
// card's slot while its native view is hidden under an overlay.

const JPEG_QUALITY = 85;
/** The largest still kept and sent for one card, in bytes. */
const MAX_JPEG = 8 * 1024 * 1024;
/** How long a covered card may stay up while its still is made and drawn, in ms. */
const COVER_TIMEOUT = 250;

function usableImage(image) {
  try {
    return image && !(typeof image.isEmpty === 'function' && image.isEmpty()) ? image : null;
  } catch (e) {
    return null;
  }
}

/** Starts reading the page's pixels now; settles as null on any failure, never rejects. */
function readPage(wc) {
  try {
    return Promise.resolve(wc.capturePage()).then(usableImage, () => null);
  } catch (e) {
    return Promise.resolve(null);
  }
}

/** The image as a JPEG within `MAX_JPEG`, or null. */
function encodeJpeg(image) {
  if (!usableImage(image)) return null;
  try {
    const jpeg = image.toJPEG(JPEG_QUALITY);
    return Buffer.isBuffer(jpeg) && jpeg.length > 0 && jpeg.length <= MAX_JPEG ? jpeg : null;
  } catch (e) {
    return null;
  }
}

function dataUrl(jpeg) {
  return `data:image/jpeg;base64,${jpeg.toString('base64')}`;
}

module.exports = { JPEG_QUALITY, MAX_JPEG, COVER_TIMEOUT, readPage, encodeJpeg, dataUrl };
