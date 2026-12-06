import assert from 'node:assert/strict';
import test from 'node:test';
import {
  fileAttachmentsFromContent, fileLabelFromContent, imageAttachmentsFromContent, imageCaptionFromContent,
  videoAttachmentsFromContent, videoCaptionFromContent,
} from '../src/zalo/helpers.js';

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

test('normalizes the native Zalo video URL without substituting its thumbnail', () => {
  const content = {
    title: '  Clip kiểm hàng  ',
    videoUrl: 'https://video.zdn.vn/original.mp4#temporary',
    thumbUrl: 'https://photo.zdn.vn/thumbnail.jpg',
  };
  assert.equal(videoCaptionFromContent(content), '  Clip kiểm hàng  ');
  assert.deepEqual(videoAttachmentsFromContent(content), [{
    type: 'video', url: 'https://video.zdn.vn/original.mp4',
  }]);
  assert.equal(videoCaptionFromContent(JSON.stringify(content)), '  Clip kiểm hàng  ');
  assert.deepEqual(videoAttachmentsFromContent(JSON.stringify(content)), videoAttachmentsFromContent(content));
  assert.deepEqual(fileAttachmentsFromContent({
    href: 'https://file-stal-1.dlfl.vn/download/1234',
    fileName: 'Kiem hang.mp4',
  }), [{ type: 'video', url: 'https://file-stal-1.dlfl.vn/download/1234', name: 'Kiem hang.mp4' }]);
  assert.deepEqual(videoAttachmentsFromContent({ thumbUrl: 'https://photo.zdn.vn/thumbnail.jpg' }), []);
  assert.deepEqual(videoAttachmentsFromContent({ videoUrl: 'http://video.zdn.vn/original.mp4' }), []);
});

test('normalizes Zalo file references and strips path components from the displayed name', () => {
  const content = {
    href: 'https://file-stal-1.dlfl.vn/download/report.pdf#temporary',
    fileUrl: 'https://file-stal-1.dlfl.vn/fallback.pdf',
    fileName: 'folder\\Bao cao.pdf',
  };
  assert.deepEqual(fileAttachmentsFromContent(content), [{
    type: 'file', url: 'https://file-stal-1.dlfl.vn/download/report.pdf', name: 'Bao cao.pdf',
  }]);
  assert.equal(fileLabelFromContent(content), '[Tệp đính kèm: Bao cao.pdf]');
});

test('rejects unsafe Zalo file references', () => {
  assert.deepEqual(fileAttachmentsFromContent({
    href: 'http://file-stal-1.dlfl.vn/report.pdf',
    fileUrl: 'https://fixture@file-stal-1.dlfl.vn/report.pdf',
    fileName: '../report.pdf',
  }), []);
});
