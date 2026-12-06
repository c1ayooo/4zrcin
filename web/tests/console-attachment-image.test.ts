// 附件块的图片判定：与服务端上传识别同一条规则——MIME 以 image/ 开头的才当
// 图片，大小写不敏感，缺省不是图片。缩略预览只给判定为图片的附件。
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { isImageAttachment } from '../src/console/attachment.ts'

test('image/* 判定为图片，其余与缺省不是', () => {
  assert.equal(isImageAttachment('image/png'), true)
  assert.equal(isImageAttachment('IMAGE/JPEG'), true)
  assert.equal(isImageAttachment('image/webp'), true)
  assert.equal(isImageAttachment(' image/gif '), true)
  assert.equal(isImageAttachment('application/octet-stream'), false)
  assert.equal(isImageAttachment('application/pdf'), false)
  assert.equal(isImageAttachment('text/plain'), false)
  assert.equal(isImageAttachment(''), false)
  assert.equal(isImageAttachment(undefined), false)
})
