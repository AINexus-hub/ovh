import json
import os
import threading
import unittest
from email import policy
from email.parser import BytesParser
from http.client import HTTPConnection
from unittest.mock import patch

import relay


RESTOCK = """🎉 VPS补货通知

套餐: vps-2027-model2-ca
子公司: US / US 区(api.us.ovhcloud.com)
时间: 2026-11-26 18:02:14

1. EU-WEST-RBX (eu-west-rbx)
   状态: 现货
2. US-EAST-VA (us-east-va)
   状态: 无货 | 预计交付: 3天

💡 快去抢购吧！"""


def west_stock():
    return {
        'kind': 'initial', 'planCode': 'vps-2027-model4', 'subsidiary': 'US',
        'time': '2026-12-14T15:23:38+08:00', 'monitored': ['Linux'],
        'datacenters': [{'name': 'US-WEST-OR', 'code': 'us-west-hil', 'events': ['Linux'],
                         'linux': 'out-of-stock', 'windows': 'available'}],
    }


class MailFormattingTests(unittest.TestCase):
    def build(self, content, stock=None):
        message = relay.build_message(content, 'sender@example.test', ['recipient@example.test'], stock)
        return BytesParser(policy=policy.default).parsebytes(message.as_bytes())

    def test_subject_and_alternative_bodies(self):
        message = self.build(RESTOCK)
        self.assertEqual(message['Subject'], 'OVH · 🎉 VPS补货通知')
        self.assertEqual(message.get_content_type(), 'multipart/alternative')
        self.assertEqual(message.get_body(('plain',)).get_content(), RESTOCK + '\n')
        html = message.get_body(('html',)).get_content()
        self.assertIn('🎉 VPS补货通知</h1>', html)
        self.assertEqual(html.count('<table '), 3)
        for text in ('vps-2027-model2-ca', 'US / US 区(api.us.ovhcloud.com)', '2026-11-26 18:02:14',
                     '1. EU-WEST-RBX (eu-west-rbx)', '2. US-EAST-VA (us-east-va)', '现货', '预计交付: 3天'):
            self.assertIn(text, html)

    def test_subject_follows_monitored_linux_not_reference_windows(self):
        message = self.build('📊 VPS初始状态', west_stock())
        self.assertEqual(message['Subject'], 'OVH · VPS-4 初始库存｜Linux 无货 · US-WEST-OR · US')
        for mime in ('plain', 'html'):
            body = message.get_body((mime,)).get_content()
            for text in ('VPS-4 2027 · 标准版', 'vps-2027-model4', '美国西部 · 希尔斯伯勒',
                         'US-WEST-OR', 'us-west-hil', '监控系统：Linux', 'Windows', '仅供参考',
                         '无货', '有货', '2026-12-14 15:23:38 +0800'):
                self.assertIn(text, body)
        html = message.get_body(('html',)).get_content()
        self.assertIn('#be123c', html)
        self.assertIn('#047857', html)

    def test_lz_multi_dc_restock_and_unknown(self):
        stock = west_stock()
        stock.update(kind='available', planCode='vps-2027-model2.LZ-eu', monitored=['Linux', 'Windows'])
        stock['datacenters'] = [
            {'name': 'EU-WEST-LZ-AMS', 'code': 'ams', 'events': ['Linux'], 'linux': 'available', 'days': 3},
            {'name': 'NEW-DC', 'code': 'new', 'events': ['Linux'], 'linux': 'available', 'windows': 'available'},
        ]
        message = self.build(RESTOCK, stock)
        self.assertEqual(message['Subject'], 'OVH · VPS-2 LZ 补货｜Linux · 2 个机房 · US')
        html = message.get_body(('html',)).get_content()
        for text in ('Local Zone', 'EU 机房', '荷兰 · 阿姆斯特丹', '预计交付：3 天', '未知', 'NEW-DC', '监控中'):
            self.assertIn(text, html)
        self.assertEqual(html.count('本次补货'), 2)
        self.assertNotIn('仅供参考', html)

    def test_stock_unavailable_escaping_and_fallback(self):
        stock = west_stock()
        stock.update(kind='unavailable', planCode='custom <script>\r\nBcc: bad')
        stock['datacenters'][0].update(name='<img src=x>', linux='out-of-stock-preorder-allowed')
        message = self.build('原通知', stock)
        self.assertNotIn('Bcc', message)
        self.assertIn('转为无货', message['Subject'])
        html = message.get_body(('html',)).get_content()
        self.assertNotIn('<script>', html)
        self.assertIn('&lt;img src=x&gt;', html)
        self.assertIn('缺货（可预订）', html)
        stock['datacenters'][0]['events'] = ['Windows']
        self.assertEqual(self.build('原通知', stock)['Subject'], 'OVH · 原通知')
        self.assertEqual(self.build('原通知', {})['Subject'], 'OVH · 原通知')

    def test_title_uses_first_nonblank_line_and_stays_single_line(self):
        message = self.build('\r\n  📦  下架通知\r\nBcc: other@example.test')
        self.assertEqual(message['Subject'], 'OVH · 📦 下架通知')
        self.assertNotIn('Bcc', message)
        self.assertEqual(self.build('标题' * 90)['Subject'], 'OVH · ' + ('标题' * 60)[:119] + '…')
        self.assertEqual(self.build('单行通知')['Subject'], 'OVH · 单行通知')

    def test_html_escapes_title_fields_and_unstructured_lines(self):
        message = self.build('<img src=x>\n\n套餐: <script>x</script> & a\n普通文字 <b>x</b>')
        html = message.get_body(('html',)).get_content()
        self.assertIn('&lt;img src=x&gt;', html)
        self.assertIn('&lt;script&gt;x&lt;/script&gt; &amp; a', html)
        self.assertIn('普通文字 &lt;b&gt;x&lt;/b&gt;', html)
        for tag in ('<img', '<script', '<b>'):
            self.assertNotIn(tag, html)

    def test_https_order_link_remains_clickable(self):
        message = self.build('🎉 下单成功\n\n订单链接: https://example.test/?a=1&b=2\n其他: javascript:alert(1)')
        html = message.get_body(('html',)).get_content()
        self.assertIn('href="https://example.test/?a=1&amp;b=2"', html)
        self.assertNotIn('href="javascript:', html)


class RelayTests(unittest.TestCase):
    def test_authenticated_delivery_with_mock_smtp(self):
        env = {
            'RELAY_TOKEN': 'test-token', 'SMTP_FROM': 'sender@example.test',
            'SMTP_TO': 'recipient@example.test, second@example.test', 'SMTP_HOST': 'smtp.example.test',
            'SMTP_PORT': '587', 'SMTP_USERNAME': 'test-user', 'SMTP_PASSWORD': 'test-password',
        }
        with patch.dict(os.environ, env), patch.object(relay.smtplib, 'SMTP') as smtp_factory:
            smtp = smtp_factory.return_value.__enter__.return_value
            smtp.send_message.return_value = {}
            with relay.RelayServer(('127.0.0.1', 0), relay.Relay) as server:
                worker = threading.Thread(target=server.serve_forever, kwargs={'poll_interval': 0.01})
                worker.start()
                self.addCleanup(worker.join)
                try:
                    conn = HTTPConnection(*server.server_address, timeout=2)
                    self.addCleanup(conn.close)
                    conn.request('POST', '/notify/wrong', body=json.dumps({'text': RESTOCK}))
                    response = conn.getresponse()
                    self.assertEqual(response.status, 404)
                    response.read()
                    smtp_factory.assert_not_called()

                    conn.request('POST', '/notify/test-token', body=json.dumps({'text': RESTOCK, 'vpsStock': west_stock()}))
                    response = conn.getresponse()
                    self.assertEqual(response.status, 200)
                    self.assertEqual(json.load(response), {'code': 0})
                finally:
                    server.shutdown()
            smtp.starttls.assert_called_once()
            smtp.login.assert_called_once_with('test-user', 'test-password')
            smtp.send_message.assert_called_once()
            message, = smtp.send_message.call_args.args
            self.assertEqual(message['Subject'], 'OVH · VPS-4 初始库存｜Linux 无货 · US-WEST-OR · US')
            self.assertEqual(message.get_content_type(), 'multipart/alternative')
            self.assertEqual(smtp.send_message.call_args.kwargs, {
                'from_addr': 'sender@example.test', 'to_addrs': ['recipient@example.test', 'second@example.test'],
            })


if __name__ == '__main__':
    unittest.main()
