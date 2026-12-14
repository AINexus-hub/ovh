# OVH 邮件中继

`relay.py` 是可选的私有 Webhook → SMTP 中继，仅依赖 Python 标准库。普通邮件主题采用 `OVH · <正文首个非空行>`，正文提供 HTML 分组样式和纯文本备选。中继不改变 OVH 控制台的通知触发条件，也不改变 Telegram 或其他 Webhook 的消息。

- 在 OVH 控制台同一私有网络中运行 `python -u /relay.py`，不要向公网发布 `8080`。
- 通过受保护的环境配置提供 `RELAY_TOKEN`、`SMTP_HOST`、`SMTP_PORT`（默认 `587`）、`SMTP_USERNAME`、`SMTP_PASSWORD`、`SMTP_FROM` 和 `SMTP_TO`（多收件人用逗号分隔）。SMTP 使用 STARTTLS；不要把真实值提交到仓库。
- 在「设置 → 通知通道」将 Webhook 指向 `http://<私有中继主机名>:8080/notify/<RELAY_TOKEN>`。请求正文中的 `text` 用于生成邮件；只有上游 SMTP 接受发信才返回成功。重新检测配置不会发送测试邮件，手动「发送测试通知」才会实际发信。

## VPS 库存邮件

同时更新控制台后端和 `relay.py`，重启两个服务后生效，不需要调整订阅或 SMTP 配置。带 `vpsStock` 的库存通知使用专用模板：

- 主题示例：`OVH · VPS-4 初始库存｜Linux 无货 · US-WEST-OR · US`。补货和转为无货的主题只列本次触发的系统。
- 按机房合并展示 Linux 和 Windows 的同一次检查结果。未订阅的系统标为「仅供参考」，不参与提醒和下单。变化通知只包含发生相应变化的机房，不代表整个站点的库存。
- 旧后端、旧综合订阅以及缺少结构化数据的消息仍按 `text` 生成普通邮件。旧中继也可继续读取新版后端的 `text`，但不会显示分系统卡片。

本地验证（SMTP 已模拟，不会发真实邮件）：

```sh
python3 -B -m unittest discover -s deploy/mail-relay -v
```
