# 第三方许可与来源

## 上游与协议兼容

VibeOne 基于 leookun/cursor-byok 的 Go 版本继续开发。感谢原作者及贡献者。
上游基线 https://github.com/leookun/cursor-byok/tree/622a57fed7cc70045dcab6b88e187b59008cb427
上游 MIT 版权及许可全文保留在根目录 LICENSE。

两份用于互操作的协议定义（proto/agent_v1.proto、proto/aiserver_v1.proto）、对应的 gen/ 生成代码、prompt/ 中的模板及工具定义、独立的协议工具和 cursor-tab-server 均源自该上游。VibeOne 增补了部分兼容字段并修改了部分模板。常规构建只使用仓库内的协议定义，不读取本机 Cursor，也不随附 Cursor 扩展快照或应用程序。

Cursor、Claude Code、Codex 等名称和商标属于各自权利人。VibeOne 为独立社区项目，与各厂商没有隶属或背书关系。MIT 许可覆盖贡献者有权许可的内容，不授予第三方产品、服务、商标或其他受保护材料的权利。使用相关服务时请遵守适用条款，包括 https://cursor.com/terms-of-service 。

## 界面资源

Source Sans 3 和 IBM Plex Mono 按 SIL Open Font License 1.1 分发。版权与全文位于 frontend/src/style/fonts/OFL-SourceSans3.txt 和 OFL-IBMPlexMono.txt，应用设置中也可查阅。

以下图标经 Iconify 和 Tailwind 转为内联 SVG，尺寸与颜色由应用样式控制。适用 Apache License 2.0，全文收录在 THIRD_PARTY_LICENSES.txt。

- Material Design Icons，Pictogrammers，https://github.com/Templarian/MaterialDesign
- Material Icons，Material Design Authors，https://github.com/material-icons/material-icons
- MingCute，MingCute Design，https://github.com/Richard9394/MingCute

## 运行库与数据

Go、前端运行库及其随附声明见 THIRD_PARTY_LICENSES.txt。可用 Go 模块路径与版本在 https://pkg.go.dev/ 查询对应版本的源代码，包括 github.com/cyphar/filepath-securejoin v0.6.1 的 BSD 和 MPL 文件（https://github.com/cyphar/filepath-securejoin/tree/v0.6.1）。项目未修改该库。

@vue/devtools-api 6.6.4 采用 MIT 许可，Copyright (c) 2014-present Evan You。许可条款同根目录 LICENSE，原文见 https://github.com/vuejs/devtools-v6/blob/v6.6.4/LICENSE 。

内置社区价格表是 BerriAI/litellm 的筛选副本，采用 MIT 许可。来源、版权与许可全文见 internal/usage/pricing/community/NOTICE 及随附的第三方许可汇编。
