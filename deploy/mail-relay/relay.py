"""Private Webhook -> STARTTLS SMTP relay for OVH Console notifications."""

import json
import os
import re
import secrets
import smtplib
import ssl
from datetime import datetime
from email.message import EmailMessage
from html import escape
from http.server import BaseHTTPRequestHandler, HTTPServer
from urllib.parse import urlsplit


FIELD = re.compile(r"^([\w /()（）.-]{1,24})(?:：\s*|:\s+)(.+)$")
ITEM = re.compile(r"^\d+\.\s+\S")


def render_value(value):
    text = escape(value)
    if value.startswith('https://') and not any(c.isspace() or ord(c) < 32 for c in value):
        try:
            url = urlsplit(value)
            if url.hostname and url.username is None:
                return f'<a href="{text}" style="color:#1d4ed8;text-decoration:underline;">{text}</a>'
        except ValueError:
            pass
    return text


def render_details(lines):
    parts = []
    rows = []

    def flush_rows():
        if rows:
            parts.append('<table role="presentation" width="100%" cellspacing="0" cellpadding="0">'
                         + "".join(rows) + '</table>')
            rows.clear()

    for line in lines:
        field = FIELD.fullmatch(line)
        if field:
            name, value = field.groups()
            css = 'padding:5px 0;vertical-align:top;'
            rows.append(f'<tr><td style="{css}width:6em;color:#475569;">{escape(name)}</td>'
                        f'<td style="{css}color:#0f172a;overflow-wrap:anywhere;">{render_value(value)}</td></tr>')
        else:
            flush_rows()
            parts.append(f'<div style="padding:3px 0;overflow-wrap:anywhere;">{escape(line)}</div>')
    flush_rows()
    return "".join(parts)


def render_html(title, lines):
    blocks = []
    block = []
    for line in [*lines, ""]:
        line = line.strip()
        if block and (not line or ITEM.match(line)):
            blocks.append(block)
            block = []
        if line:
            block.append(line)

    sections = []
    for block in blocks:
        heading = ""
        if ITEM.match(block[0]):
            heading = f'<div style="font-weight:bold;margin-bottom:4px;">{escape(block[0])}</div>'
            block = block[1:]
        sections.append('<div style="margin:12px 0 0;padding:12px 14px;'
                        'background:#f8fafc;border:1px solid #e2e8f0;border-radius:8px;">'
                        + heading + render_details(block) + '</div>')

    return ('<!doctype html><html lang="zh-CN"><head><meta charset="utf-8">'
            '<meta name="viewport" content="width=device-width, initial-scale=1"></head>'
            '<body style="margin:0;background:#f1f5f9;">'
            '<div style="max-width:600px;margin:0 auto;padding:16px;">'
            '<div style="padding:18px;background:#ffffff;border:1px solid #e2e8f0;'
            'border-radius:12px;font:15px/1.55 system-ui,sans-serif;color:#0f172a;">'
            '<div style="font-size:12px;font-weight:bold;color:#475569;">OVH</div>'
            f'<h1 style="font-size:21px;line-height:1.35;margin:5px 0 14px;">{escape(title)}</h1>'
            + "".join(sections) + '</div></div></body></html>')


# 仅翻译机房位置。库存、可选机房和通知范围均由控制台传入。
LOCATIONS = {
    'US-WEST-OR': '美国西部 · 希尔斯伯勒', 'US-EAST-VA': '美国东部 · 文特希尔',
    'US-EAST-LZ-ATL': '美国 · 亚特兰大', 'US-EAST-LZ-DAL': '美国 · 达拉斯',
    'US-EAST-LZ-MIA': '美国 · 迈阿密', 'US-EAST-LZ-NYC': '美国 · 纽约',
    'US-WEST-LZ-DEN': '美国 · 丹佛', 'US-WEST-LZ-LAX': '美国 · 洛杉矶',
    'US-WEST-LZ-PAO': '美国 · 帕洛阿尔托', 'US-WEST-LZ-SEA': '美国 · 西雅图',
    'DE': '德国 · 林堡', 'UK': '英国 · 埃里斯', 'EU-WEST-RBX': '法国 · 鲁贝',
    'EU-SOUTH-MIL': '意大利 · 米兰', 'EU-CENTRAL-LZ-PRG': '捷克 · 布拉格',
    'EU-CENTRAL-LZ-SOF': '保加利亚 · 索非亚', 'EU-NORTH-LZ-STO': '瑞典 · 斯德哥尔摩',
    'EU-SOUTH-LZ-MAD': '西班牙 · 马德里', 'EU-WEST-LZ-AMS': '荷兰 · 阿姆斯特丹',
    'EU-WEST-LZ-BRU': '比利时 · 布鲁塞尔', 'EU-WEST-LZ-DLN': '爱尔兰 · 都柏林',
    'EU-WEST-LZ-MRS': '法国 · 马赛', 'EU-WEST-LZ-VIE': '奥地利 · 维也纳',
    'EU-WEST-LZ-ZRH': '瑞士 · 苏黎世', 'GRA': '法国 · 格拉沃利讷',
    'SBG': '法国 · 斯特拉斯堡', 'RBX': '法国 · 鲁贝', 'BHS': '加拿大 · 博阿尔诺',
    'CA-EAST-TOR-A': '加拿大 · 多伦多', 'YNM': '印度 · 孟买', 'WAW': '波兰 · 华沙',
    'SGP': '新加坡', 'SYD': '澳大利亚 · 悉尼', 'FRA': '德国 · 法兰克福', 'LON': '英国 · 伦敦',
}
SYSTEMS = ('Linux', 'Windows')
KINDS = {'initial': '初始库存', 'available': '补货', 'unavailable': '转为无货'}
STATUSES = {
    'available': ('有货', '#047857'), 'out-of-stock': ('无货', '#be123c'),
    'out-of-stock-preorder-allowed': ('缺货（可预订）', '#92400e'),
    'unavailable': ('不可用', '#be123c'),
}


def stock_label(dc, system):
    return STATUSES.get(dc.get(system.lower()), ('未知', '#64748b'))


def stock_subject(stock, model):
    # 只汇总本次事件。未订阅系统的现货不能把标题变成「有货」。
    dcs = stock['datacenters']
    kind = stock['kind']
    systems = [s for s in SYSTEMS if any(s in dc['events'] for dc in dcs)]
    if kind == 'initial' and len(dcs) == 1:
        focus = ' / '.join(f'{s} {stock_label(dcs[0], s)[0]}' for s in systems)
    else:
        focus = ' / '.join(systems)
    where = dcs[0]['name'] or dcs[0]['code']
    if len(dcs) > 1:
        where = f'{len(dcs)} 个机房'
    return f"{model} {KINDS[kind]}｜{focus} · {where} · {stock['subsidiary']}"


def render_stock(stock):
    kind = stock['kind']
    event = KINDS[kind]
    plan = stock['planCode']
    site = stock['subsidiary']
    monitored = stock['monitored']
    dcs = stock['datacenters']
    if not (isinstance(monitored, list) and monitored and all(s in SYSTEMS for s in monitored)
            and isinstance(dcs, list) and dcs and isinstance(site, str) and isinstance(plan, str)):
        raise ValueError('invalid stock summary')
    for dc in dcs:
        if not (isinstance(dc, dict) and isinstance(dc['events'], list) and dc['events']
                and all(s in monitored for s in dc['events'])
                and isinstance(dc['name'], str) and isinstance(dc['code'], str)):
            raise ValueError('invalid datacenter')
    stamp = datetime.fromisoformat(stock['time'].replace('Z', '+00:00')).strftime('%Y-%m-%d %H:%M:%S %z')
    match = re.fullmatch(r'vps-(\d{4})-model(\d+)(\.LZ)?(?:-(eu|ca))?', plan, re.I)
    model = heading = plan
    if match:
        year, number, lz, region = match.groups()
        model = f'VPS-{number}' + (' LZ' if lz else '')
        heading = f'VPS-{number} {year} · ' + ('Local Zone' if lz else '标准版')
        if region:
            heading += ' · ' + region.upper() + ' 机房'
    subject = stock_subject(stock, model)
    scope = '监控系统：' + ' / '.join(monitored)
    plain = [subject, heading, plan, scope]
    cards = []
    for dc in dcs:
        name = dc['name'] or dc['code']
        location = LOCATIONS.get(name.upper(), '')
        caption = ' · '.join(x for x in (location, dc['code'] if dc['code'] != name else '') if x)
        plain.extend(['', name, caption])
        rows = []
        for system in SYSTEMS:
            status, color = stock_label(dc, system)
            role = '监控中' if system in monitored else '仅供参考'
            if kind != 'initial' and system in dc['events']:
                role = '本次补货' if kind == 'available' else '本次缺货'
            plain.append(f'{system}：{status}（{role}）')
            rows.append('<tr><td style="padding:8px 0;border-top:1px solid #e2e8f0;">'
                        f'<strong>{system}</strong> <span style="font-size:12px;color:#64748b;">{role}</span></td>'
                        f'<td align="right" style="border-top:1px solid #e2e8f0;color:{color};font-weight:bold;">'
                        f'● {status}</td></tr>')
        delivery = ''
        if dc.get('days', 0) > 0:
            days = int(dc['days'])
            plain.append(f'预计交付：{days} 天')
            delivery = f'<div style="color:#475569;font-size:13px;">预计交付：{days} 天</div>'
        cards.append('<div style="margin:14px 0;padding:14px 16px 8px;border:1px solid #dbe3ee;border-radius:10px;">'
                     f'<strong style="font-size:17px;">{escape(name)}</strong>'
                     f'<div style="font-size:13px;color:#475569;margin:2px 0 10px;">{escape(caption)}</div>'
                     '<table role="presentation" width="100%" cellspacing="0" cellpadding="0">'
                     + ''.join(rows) + '</table>' + delivery + '</div>')
    note = '首次检查，仅记录当前库存。' if kind == 'initial' else '仅列出本次发生变化的机房。'
    plain.extend(['', note, '检查时间：' + stamp])
    accent = {'initial': '#1d4ed8', 'available': '#047857', 'unavailable': '#be123c'}[kind]
    html = ('<!doctype html><html lang="zh-CN"><head><meta charset="utf-8">'
            '<meta name="viewport" content="width=device-width, initial-scale=1"></head>'
            '<body style="margin:0;background:#f1f5f9;">'
            '<div style="max-width:560px;margin:0 auto;padding:12px;">'
            f'<div style="background:#fff;padding:20px;border-top:4px solid {accent};border-radius:12px;'
            'font:15px/1.55 system-ui,sans-serif;color:#0f172a;overflow-wrap:anywhere;">'
            f'<div style="font-size:14px;font-weight:bold;color:{accent};">OVH · {escape(site)} 站 · {event}</div>'
            f'<h1 style="font-size:22px;line-height:1.4;margin:6px 0 2px;">{escape(heading)}</h1>'
            f'<div style="color:#64748b;font-size:13px;">{escape(plan)}</div>'
            f'<div style="margin-top:10px;">{scope}</div>' + ''.join(cards)
            + f'<div style="color:#64748b;font-size:13px;">{note}<br>检查时间：{stamp}</div>'
            '</div></div></body></html>')
    return subject, '\n'.join(plain), html


def build_message(content, sender, recipients, stock=None):
    lines = content.strip().splitlines()
    title = lines[0].strip() if lines else "通知"
    html = None
    if isinstance(stock, dict):
        try:
            title, content, html = render_stock(stock)
        except (KeyError, TypeError, ValueError, AttributeError, OverflowError):
            # 新字段不完整时仍送达原文，不能丢掉补货提醒。
            pass
    if html is None:
        html = render_html(title, lines[1:])
    # Keep mail headers to a single, concise line, independent of the body format.
    subject_title = " ".join(title.split())
    if len(subject_title) > 120:
        subject_title = subject_title[:119].rstrip() + "…"
    message = EmailMessage()
    message['From'] = sender
    message['To'] = ', '.join(recipients)
    message['Subject'] = 'OVH · ' + subject_title
    message.set_content(content)
    message.add_alternative(html, subtype='html')
    return message


def deliver(content, stock=None):
    recipients = [x.strip() for x in os.environ['SMTP_TO'].split(',') if x.strip()]
    sender = os.environ['SMTP_FROM']
    message = build_message(content, sender, recipients, stock)
    with smtplib.SMTP(os.environ['SMTP_HOST'], int(os.environ.get('SMTP_PORT', '587')), timeout=7) as smtp:
        smtp.starttls(context=ssl.create_default_context())
        smtp.login(os.environ['SMTP_USERNAME'], os.environ['SMTP_PASSWORD'])
        refused = smtp.send_message(message, from_addr=sender, to_addrs=recipients)
    if refused:
        raise RuntimeError('SMTP refused one or more recipients')


class Relay(BaseHTTPRequestHandler):
    def log_message(self, *_):
        pass

    def reply(self, status, payload):
        body = json.dumps(payload).encode()
        self.send_response(status)
        self.send_header('Content-Type', 'application/json')
        self.send_header('Content-Length', str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def do_POST(self):
        if not secrets.compare_digest(self.path, '/notify/' + os.environ['RELAY_TOKEN']):
            self.reply(404, {'code': 404})
            return
        try:
            size = int(self.headers.get('Content-Length', '0'))
            # Webhook 还包含四份兼容文本，留出多机房双系统汇总的空间。
            if not 0 < size <= 65536:
                raise ValueError()
            payload = json.loads(self.rfile.read(size))
            content = payload['text']
            if not isinstance(content, str) or not content.strip():
                raise ValueError()
        except (ValueError, KeyError, TypeError):
            self.reply(400, {'code': 400})
            return
        try:
            deliver(content, payload.get('vpsStock'))
        except Exception as e:
            print('SMTP delivery failed:', type(e).__name__, flush=True)
            self.reply(502, {'code': 502})
            return
        print('SMTP accepted notification', flush=True)
        self.reply(200, {'code': 0})


class RelayServer(HTTPServer):
    def get_request(self):
        conn, address = super().get_request()
        conn.settimeout(8)
        return conn, address


if __name__ == '__main__':
    RelayServer(('0.0.0.0', 8080), Relay).serve_forever()
