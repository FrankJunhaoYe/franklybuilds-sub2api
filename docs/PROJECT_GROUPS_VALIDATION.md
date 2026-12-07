# 项目组改造验证记录

日期：2026-12-07。源码基线：`be949bed1e64235d838a027078c4e762f66708de`。

## 已完成

- 前端 TypeScript 类型检查和 Vite 生产构建通过。
- 定向前端测试通过：Keys 31 项、Register 11 项、项目组视图 2 项、i18n 完整性 3 项，共 47 项。
- 前端变更文件 ESLint 检查通过。
- 后端相关包编译及服务程序构建通过。
- 两项邀请凭证审计脱敏测试通过，覆盖 JSON 请求体和 URL 参数。
- 钱包扣款、用量结算、异步图片预留和固定费用预留的现有定向后端单元测试通过：`go test -tags unit -run 'Test(DeductUsageBillingBalance|ApplyUsageBillingEffects|ReserveUsageBillingBatchImageBalance|ReserveFixedCharge)' ./internal/repository ./internal/service`。
- 新数据库集成测试文件已通过编译，尚未执行其中的业务断言。

## 未完成的运行验证

`TestIndependentProjectMemberPaymentsAndPrivacy` 覆盖邮箱不匹配、重复接受邀请、普通账户保留、专属倍率、负责人钱包不足、项目与个人拆分、报表隐私、不透支及退组中的在途结算。

测试环境下载 PostgreSQL 和 Redis 镜像时失败，出现 `unexpected EOF` 和 registry blob 读取 `EOF`。测试启动等待超时，业务断言没有执行。不能将编译通过或测试环境启动失败记成数据库测试通过。

因此，此改动应先保持草稿，恢复数据库测试条件后运行以上定向测试及现有两个旧成员兼容测试。实际 SMTP 投递、登录后的完整浏览器流程和真实模型请求均未验收。

## 环境与数据

旧子用户、正式数据库和线上服务未改动。未执行发布、合并或部署。临时前端依赖安装目录和两个验证二进制已清理；用于本地前端验证的依赖链接和静态构建产物不纳入 Git。测试容器、镜像、卷及构建缓存均未成功创建，Docker Desktop 已恢复为停止状态。
