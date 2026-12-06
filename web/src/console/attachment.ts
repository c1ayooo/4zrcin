// 附件块的图片判定：MIME 以 image/ 开头的才当图片（与服务端上传的识别同一
// 条规则——上传会把嗅探出的位图改记为 image/*）。大小写不敏感，缺省不是。

export function isImageAttachment(mime?: string): boolean {
  return !!mime && mime.trim().toLowerCase().startsWith('image/')
}
