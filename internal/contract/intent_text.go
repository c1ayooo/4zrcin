package contract

// ChineseIntentText 约定写入意图的正文语言。
const ChineseIntentText = "意图标题、说明和验收标准用简体中文撰写，通过接口保存时同样适用。项目名、标识符、命令和引用原文按原样保留。\n"

// ChineseFactText 约定写入事实的叙述文字的语言：标题、摘要、正文与各内容
// 槽位用简体中文，原文材料不翻译。声明（writeHandoff）与按证据补写（verifier）
// 两处渲染同一句，规则只有一份；不按 kind 各写一遍——所有 kind 的标题与摘要
// 都在它的覆盖面里。
const ChineseFactText = "标题、摘要、正文与各内容槽位的叙述文字用简体中文写；接口路径、报文、字段名、命令、错误原文与标识符保持原文，不翻译。"
