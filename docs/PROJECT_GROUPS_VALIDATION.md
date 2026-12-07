# 项目组改造验证记录

日期：2026-12-07。源码基线：`be949bed1e64235d838a027078c4e762f66708de`。

## 已完成

- 前端 TypeScript 类型检查和 Vite 生产构建通过。
- 定向前端测试通过：Keys 31 项、Register 11 项、项目组视图 2 项、i18n 完整性 3 项，共 47 项。
- 前端变更文件 ESLint 检查通过。
- 后端相关包编译及服务程序构建通过。
- 两项邀请凭证审计脱敏测试通过，覆盖 JSON 请求体和 URL 参数。
- 钱包扣款、用量结算、异步图片预留和固定费用预留的现有定向后端单元测试通过：`go test -tags unit -run 'Test(DeductUsageBillingBalance|ApplyUsageBillingEffects|ReserveUsageBillingBatchImageBalance|ReserveFixedCharge)' ./internal/repository ./internal/service`。
- GitHub CI 在提交 `7a9d0254dc62ab1acc9ddde7797ddffeb36d24c4` 上通过完整后端 unit、integration、前端、静态检查和发布脚本检查：https://github.com/FrankJunhaoYe/franklybuilds-sub2api/actions/runs/47844804855 。integration 包含新成员付款/隐私与两个旧成员兼容测试，未采用无 Docker 时的本地跳过路径。
- 发布前 CI 发现并修正旧测试配置：Key 接口契约补充付款模式字段，认证 SQLite 测试表补充 `legacy_managed`。相关接口契约、OAuth、注册和登录定向测试通过。
- 修正旧计费调用未返回结算结果时，后台入账任务读取空结果的问题；两项现有 `TestPostUsageQuotaPersistence*` 测试通过。

## 数据库与线上验证范围

`TestIndependentProjectMemberPaymentsAndPrivacy` 覆盖邮箱不匹配、重复接受邀请、普通账户保留、专属倍率、负责人钱包不足、项目与个人拆分、报表隐私、不透支及退组中的在途结算。

测试环境下载 PostgreSQL 和 Redis 镜像时失败，出现 `unexpected EOF` 和 registry blob 读取 `EOF`。测试启动等待超时，业务断言没有执行。不能将编译通过或测试环境启动失败记成数据库测试通过。

数据库集成验证已由以上 GitHub CI 完成。本地因镜像下载失败而未执行的记录保留为环境限制。实际 SMTP 投递、登录后的完整浏览器流程和真实模型请求均未验收。

## 环境与数据

旧子用户、正式数据库和线上服务未改动。发布不包含部署。临时前端依赖安装目录和两个验证二进制已清理；用于本地前端验证的依赖链接和静态构建产物不纳入 Git。本地重试未创建容器、卷或完整测试镜像，已取消停滞的下载，Docker Desktop 恢复为停止状态。升级与回退限制见 `docs/research-workspaces.md`。
