import assert from 'node:assert/strict';
import test from 'node:test';
import { imageAttachmentsFromContent, imageCaptionFromContent } from '../src/zalo/helpers.js';

test('normalizes original Zalo photo references and preserves the real caption', () => {
  const content = {
    description: '  Phiếu xuất kho cần kiểm tra  ',
    href: 'https://photo.zdn.vn/preview.jpg',
    rawUrl: 'https://photo.zdn.vn/raw.jpg',
    hdUrl: 'https://photo.zdn.vn/hd.jpg#fragment',
    oriUrl: 'https://photo.zdn.vn/original.jpg',
    url: 'https://photo.zdn.vn/fallback.jpg',
  };

  assert.equal(imageCaptionFromContent(content), '  Phiếu xuất kho cần kiểm tra  ');
  assert.deepEqual(imageAttachmentsFromContent(content), [
    { type: 'image', url: 'https://photo.zdn.vn/original.jpg' },
  ]);
});

test('normalizes legacy full-size and thumbnail Zalo photo variants', () => {
  assert.deepEqual(imageAttachmentsFromContent({
    params: JSON.stringify({ hd: 'https://photo.zdn.vn/from-params.jpg' }),
    href: 'https://photo.zdn.vn/preview.jpg',
    thumb: 'https://photo.zdn.vn/thumb.jpg',
  }), [{ type: 'image', url: 'https://photo.zdn.vn/from-params.jpg' }]);
  assert.deepEqual(imageAttachmentsFromContent({
    params: '{malformed',
    thumb: 'https://photo.zdn.vn/thumb.jpg',
  }), [{ type: 'image', url: 'https://photo.zdn.vn/thumb.jpg' }]);
  assert.equal(imageCaptionFromContent({ caption: '  ảnh không có description  ' }),
    '  ảnh không có description  ');
});

test('rejects unsafe photo references before they enter the signed request', () => {
  assert.deepEqual(imageAttachmentsFromContent({
    oriUrl: 'http://photo.zdn.vn/plain.jpg',
    hdUrl: 'https://fixture@photo.zdn.vn/private.jpg',
    rawUrl: 'https://photo.zdn.vn:8443/nonstandard.jpg',
    href: 'not a URL',
  }), []);
  assert.equal(imageCaptionFromContent({ description: 42 }), '');
});
