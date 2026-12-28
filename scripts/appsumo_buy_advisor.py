#!/usr/bin/env python3
"""
AppSumo Weekly Buy Advisor & Asset-Aware Deal Recommender
=========================================================
Scans live/synced AppSumo deals against purchased assets and Memory Center.
Filters out duplicate wheels and commodities.
If no novel high-value deals are needed, strictly recommends NOTHING (zero duplicate noise).
If a genuine capability gap is discovered, formats a structured Chinese recommendation and syncs to Notion.

Cadence Card: CAD-20261007-appsumo-weekly-buy-advisor
Target Notion Page: https://app.notion.com/p/cadence-AppSumo-3f2e1b432393815a97e2e06c9efcbfdc
"""

import argparse
import datetime
import fcntl
import json
import os
import re
import shutil
import sqlite3
import subprocess
import sys
import tempfile
import time
import urllib.error
import urllib.request
from pathlib import Path
from typing import Any, Dict, List, Optional, Set, Tuple


class DeliveryError(RuntimeError):
    """Raised when external notification delivery fails critically."""
    pass


def write_state_atomic(path: Path, data: dict) -> None:
    """Atomically writes JSON state to path using tempfile + fsync + os.replace."""
    path.parent.mkdir(parents=True, exist_ok=True)
    tmp_fd, tmp_path_str = tempfile.mkstemp(dir=path.parent, prefix=".state.", suffix=".tmp")
    tmp_path = Path(tmp_path_str)
    try:
        with os.fdopen(tmp_fd, "w", encoding="utf-8") as f:
            json.dump(data, f, indent=2, ensure_ascii=False)
            f.flush()
            os.fsync(f.fileno())
        tmp_path.replace(path)
    except Exception:
        if tmp_path.exists():
            tmp_path.unlink(missing_ok=True)
        raise

def _resolve_tools_file(filename: str) -> Path:
    env_val = os.environ.get("APPSUMO_ASSETS_PATH")
    if env_val and filename == "appsumo_purchased_assets.md":
        return Path(env_val).expanduser()
    for match in Path.home().glob(f"Documents/*/*/*Brain*/05 - Memory Center/tools/{filename}"):
        if match.exists():
            return match
    return Path(__file__).resolve().parent.parent / "data" / filename

# Default paths
DEFAULT_ASSETS_MD = _resolve_tools_file("appsumo_purchased_assets.md")
DEFAULT_PURCHASES_MD = _resolve_tools_file("appsumo_purchases.md")
DEFAULT_APPSUMO_DB = Path(
    os.environ.get("APPSUMO_DB_PATH", str(Path.home() / "Library/Application Support/appsumo-cli/appsumo.db"))
).expanduser()
DEFAULT_NOTION_PAGE_ID = "3f2e1b43-2393-815a-97e2-e06c9efcbfdc"
CADENCE_ID = "CAD-20261007-appsumo-weekly-buy-advisor"

# These are classification facts only. The AI-pool export deliberately does not
# reuse the legacy quality, overlap, rating, review-count, or keyword rules.
NON_SOFTWARE_CATEGORIES = {
    "ebook", "ebooks", "course", "courses", "education-content", "templates",
    "template", "fonts", "stock-photos", "stock photos", "freebie",
}
NON_SOFTWARE_SUBCATEGORIES = {
    "business courses", "skills & learning", "templates & fonts", "stock photos",
    "ebooks", "courses", "printables", "prompts & guides",
}

# Primary competitor niches that represent a genuine capability gap NOT covered by generic owned tools
# (Keep configurable; note that ManyChat / Comment-to-DM was live-verified on 2026-11-08 to be 100% covered for $0 by Zernio Usage-Based /v1/comment-automations + 10,000 free outbound DMs/mo).
GAP_EXEMPT_COMPETITORS: Dict[str, Dict[str, Any]] = {}

# Known mapping of competitor keywords ("alternative_to") to owned assets
COMPETITOR_TO_OWNED_ASSET = {
    # Workflow, RPA & Integrations
    "zapier": "Albato + n8n + ZeroWork (已拥有 134+ 自动化流与 RPA 编排)",
    "make": "Albato + n8n (已拥有企业级自托管与云端多租户集成)",
    "integromat": "Albato + n8n",
    "pabbly": "Albato + n8n",
    "konnectzit": "Albato + Bit Integrations",
    "bubble": "Albato + n8n + Webhook Hub (本地与云端原生架构)",
    "appsheet": "Albato + n8n + Webhook Hub",
    "process street": "Albato + n8n (自建标准审批与工作流引擎)",
    # Reviews, Feedback & Feature Requests
    "trustpilot": "TrustMate.io (已拥有 AppSumo 1000 终身版，多站点 1000 邀评/月)",
    "loox": "TrustMate.io",
    "judge.me": "TrustMate.io",
    "yotpo": "TrustMate.io",
    "reviews.io": "TrustMate.io",
    "birdeye": "TrustMate.io",
    "podium": "TrustMate.io",
    "stamped": "TrustMate.io",
    "videoask": "TrustMate.io + CX Genie",
    "canny": "TrustMate.io + GitHub/Notion 统一需求中枢",
    "featurebase": "TrustMate.io + GitHub/Notion 统一需求中枢",
    "uservoice": "TrustMate.io + GitHub/Notion 统一需求中枢",
    # Links, QR Codes & Bio-pages
    "bitly": "SleekBio (已购终身资产) + BetterLinks (本地独立短链与像素系统)",
    "rebrandly": "SleekBio + BetterLinks",
    "linktree": "SleekBio (已购终身资产)",
    # Virtual Meetings, Events & Webinars
    "zoom": "GoBrunch (已购终身会议资产) + Google Meet / Discord",
    "hopin": "GoBrunch (已购终身虚拟活动空间资产)",
    "on24": "GoBrunch (已购终身虚拟活动空间资产)",
    # Analytics & Data Visualization
    "flourish": "本地可视化工具链 (Chart.js / Recharts / Logic Sheet / Python 分析)",
    "matterport": "非核心业务领域 (360度房产虚拟看房，非软件开发与电商核心杠杆)",
    # Email Verification & Deliverability
    "hunter.io": "Email Checkpoint + Encharge (已拥有邮件防投递与有效性校验底座)",
    "zerobounce": "Email Checkpoint (已购终身邮件退信校验资产)",
    "neverbounce": "Email Checkpoint",
    # Popups & Lead Generation
    "optinmonster": "Taku (taku.cool, 已拥有 3 个生产 Space 及 REST API 自动化)",
    "sleeknote": "Taku",
    "sumo": "Taku",
    "wisepops": "Taku",
    "poptin": "Taku",
    "convertbox": "Taku",
    # Checkout & Digital Commerce
    "thrivecart": "Zylvie (已拥有高转化独立结算与许可分发系统)",
    "samcart": "Zylvie",
    "gumroad": "Zylvie",
    "payhip": "Zylvie",
    "lemon squeezy": "Zylvie",
    # Social Media & Messaging
    "buffer": "Late / Zernio (已拥有多渠道社交调度 + 统一短信/RCS/iMessage API)",
    "hootsuite": "Late / Zernio",
    "later": "Late / Zernio",
    "metricool": "Late / Zernio",
    "sprout social": "Late / Zernio",
    "ocoya": "Late / Zernio",
    "predis": "Late / Zernio",
    "manychat": "Late / Zernio (Usage-Based 免费自带 /v1/comment-automations 评论转私信、Story 回复触发、Follow Gate 与 10,000 条/月免费私信)",
    # Email Marketing
    "mailchimp": "SendFox + Encharge (已拥有邮件自动化与受众细分)",
    "activecampaign": "Encharge + SendFox",
    "convertkit": "SendFox + Encharge",
    "klaviyo": "Encharge",
    "brevo": "SendFox + Encharge",
    "sendinblue": "SendFox + Encharge",
    # Forms & Scheduling
    "typeform": "GoZen Forms.Ai + TidyCal",
    "calendly": "TidyCal (已拥有日历排期终身版)",
    "jotform": "GoZen Forms.Ai",
    "surveymonkey": "GoZen Forms.Ai",
    "gravity forms": "GoZen Forms.Ai",
    # Customer Support & Chatbots
    "intercom": "CX Genie + Zernio (已拥有 AI 客服聊天机器人与 Webhook 集成)",
    "tidio": "CX Genie",
    "zendesk": "CX Genie",
    "livechat": "CX Genie",
    "crisp": "CX Genie",
    # WordPress Internal Linking & Related Posts (Architectural Mismatch: Production Blogs on BuildFast / Next.js SSG)
    "link whisper": "BuildFast + Notion SSOT + 本地 seo-copilot (生产博客已全量由 BuildFast/Next.js 承载，WP Post 已全量下架)",
    "internal link juicer": "BuildFast + Notion SSOT + 本地 seo-copilot",
    "linkstorm": "BuildFast + Notion SSOT + 本地 seo-copilot",
    # SEO & Indexing
    "yoast": "Squirrly SEO + Cromojo (已拥有 AI SEO 终身版与自动收录)",
    "rank math": "Squirrly SEO",
    "aioseo": "Squirrly SEO",
    "ahrefs": "Squirrly SEO + Google Search Console / Screaming Frog 本地技能",
    "semrush": "Squirrly SEO + Screaming Frog 本地技能",
    "screaming frog": "本地 Python SEO 爬虫与 Screaming Frog 授权",
    # E-commerce Visuals & Design
    "canva": "本地 Figma + Design Tokens + SVG Generator (无需消费低端套版工具)",
    "photoroom": "WeShop AI + SellerPic (已拥有模特实景换装与电商图处理)",
    "flair.ai": "WeShop AI",
    "clipdrop": "WeShop AI",
    # Audio & Video
    "krisp": "Xound (已拥有 AI 降噪与音频修复)",
    "adobe podcast": "Xound",
    "descript": "Xound + Minvo (已拥有 AI 剪辑与去噪套件)",
    "speechelo": "ElevenLabs + EaseUS VoiceWave (本地权威 TTS 技能)",
    "powtoon": "Remotion + Manim + Kling/Seedance (本地编程式与 AI 视频套件)",
    "kapwing": "本地 Remotion + NewType-Cut + VideoCut + Kling/Seedance/Flow2API 本地视频智能体套件",
    "freepik": "本地 Figma + SVG Generator + WeShop AI + Seedream 4.5",
    "higgsfield": "本地 seedance-video-generator + piapi-video-generator + flow2api 原生 API",
    # Flipbooks, Readers & Documents
    "issuu": "FlipBooklets (已拥有终身版交互式 3D 翻页书与全白标 Edge Gateway)",
    "flipsnack": "FlipBooklets (已拥有终身版交互式 3D 翻页书)",
    "heyzine": "FlipBooklets",
    "calameo": "FlipBooklets",
    # RPA, Web Scraping & Crawlers
    "browse ai": "ZeroWork (已购 AppSumo 终身 RPA 资产) + ego-browser / 本地自动化技能",
    "uipath": "ZeroWork (已购 AppSumo 终身 RPA 资产) + n8n / 本地自动化技能",
    "bardeen": "ZeroWork + n8n",
    "axiom": "ZeroWork + n8n",
    # Databases & Spreadsheets
    "airtable": "Boost.space (已购终身数据库集成) + Logic Sheet + Baserow / Notion 统一中枢",
    "monday.com": "Boost.space + Notion 统一中枢",
    "smartsheet": "Boost.space + Logic Sheet",
    # Legal, E-Sign & Contracts
    "docusign": "Nutrient DWS (nutrient-document-processing 技能) + 本地数字签名与 PDF 流水线",
    "pandadoc": "Nutrient DWS (nutrient-document-processing 技能) + 本地数字签名",
    "signwell": "Nutrient DWS",
    # Programmatic Image & Video APIs
    "bannerbear": "本地 Remotion + SVG Generator + nutrient-document-processing 研发套件",
    "placid": "本地 Remotion + SVG Generator 研发套件",
    # AI Meeting & Notetakers
    "otter.ai": "Letterly (已购终身语音资产) + 本地 transcribe-media / Whisper 技能",
    "granola": "Letterly + 本地 transcribe-media 技能",
    "fireflies": "Letterly + 本地 transcribe-media 技能",
    "fathom": "Letterly + 本地 transcribe-media 技能",
    # RSS & Feed Monitors
    "feedly": "本地 opennews 技能 + n8n 自动化监控流水线",
    "inoreader": "本地 opennews 技能 + n8n 自动化监控流水线",
    "newsblur": "本地 opennews 技能 + n8n 自动化监控流水线",
    # YouTube SEO & Growth
    "tubebuddy": "vidiq-mcp (已拥有集成技能) + youtube-data-cli / youtube-research-video-topic",
    "vidiq": "vidiq-mcp (已拥有集成技能) + youtube-data-cli / youtube-research-video-topic",
    # Email Inboxes & AI Assistants
    "superhuman": "email-ops + SendFox / Encharge (本地邮件智能体管理与营销资产)",
    "fyxer.ai": "email-ops + SendFox / Encharge",
    "inbox zero": "email-ops",
    # Ads Optimization & Cold Outreach
    "adespresso": "Adsbot (已拥有 Google Ads 自动化诊断与优化)",
    "wordstream": "Adsbot",
    "optmyzr": "Adsbot",
    "lemlist": "Clodura.AI + SendFox / Encharge (已拥有多套邮件序列与拓客底座)",
    "heyreach": "Clodura.AI + LinkedIn Watcher (现有工作区自动化)",
    "dripify": "Clodura.AI + LinkedIn Watcher",
    # AI Copywriting & Agents
    "copy.ai": "Claude / Gemini / GPT-4 + 本地 NewType / Luogen 技能",
    "jasper": "Claude / Gemini / GPT-4 + Squirrly SEO AI",
    "grammarly": "Claude / Gemini / GPT-4 + 本地智能体写作技能",
    "wisprflow": "Letterly + 本地语音转录与 AI 流水线",
    "lovable": "Antigravity + Claude DevFleet (原生 AI 智能体工程集群)",
    "replit": "Antigravity + 本地 A-coding 研发工作区",
    "poppy ai": "本地 poppy-mcp 技能 (已接入 Poppy AI 视觉白板生态) + NewType / NotebookLM 智能体流水线",
    # CRM & Sales Pipeline
    "hubspot": "FluentCRM + Clodura.AI (已拥有企业级邮件 CRM 与 B2B 客户管理底座)",
    "pipedrive": "FluentCRM + Clodura.AI",
    "salesforce": "FluentCRM + Clodura.AI",
    "zoho": "FluentCRM + Clodura.AI",
    # Influencer Marketing & Creator Discovery
    "modash": "EezyCollab (已拥有激活终身资产: 红人发现与品牌合作平台)",
    "upfluence": "EezyCollab (已拥有红人发现与合作平台终身资产)",
    "grin": "EezyCollab",
    # Novel & Long-form AI Writing
    "novelcrafter": "本地 NewType / Luogen + Claude / Gemini 智能体写作套件",
    "scrivener": "本地 NewType / Luogen + Claude / Gemini 智能体写作套件",
    # E-commerce Platform & Checkout
    "shopify": "Zylvie (已购终身独立结算系统) + WooCommerce/ShopEngine Plus",
    "bigcommerce": "Zylvie + WooCommerce/ShopEngine Plus",
    "squarespace": "Zylvie + WooCommerce/ShopEngine Plus",
    # Website Builders & Newsletters
    "webflow": "本地全栈工程 + WordPress (已拥有生产级多站点架构与独立建站能力)",
    "wix": "本地全栈工程 + WordPress",
    "framer": "本地全栈工程 + WordPress",
    "substack": "SendFox + Encharge (已拥有邮件订阅营销与受众资产)",
    # Security & Error Monitoring
    "sentry": "本地 security-scan + github-ops 技能及 GitHub 原生安全工作流",
    "gitlab": "本地 security-scan + github-ops 技能及 GitHub 原生安全工作流",
    # Lead Contact Discovery & Verification
    "apollo": "Clodura.AI + Email Checkpoint (已拥有 B2B 拓客与邮箱有效性清洗终身资产)",
    "apollo.io": "Clodura.AI + Email Checkpoint",
    "lusha": "Clodura.AI + Email Checkpoint",
    "cognism": "Clodura.AI + Email Checkpoint",
}

# Subcategories saturated by existing assets
SATURATED_SUBCATEGORIES = {
    "Feedback & Reviews": "TrustMate.io (已拥有评价收集与展示轮子)",
    "Popups & Notifications": "Taku (taku.cool, 已拥有弹窗与触达中心)",
    "Social Media Management": "Zernio / Late (已拥有全平台社媒与消息 API)",
    "Automation & Integration": "Albato + n8n (已拥有完整工作流集成)",
    "Workflow Automation": "Albato + n8n (已拥有 134+ 自动化流)",
    "Scheduling": "TidyCal (已拥有日程预约系统)",
    "Forms & Surveys": "GoZen Forms.Ai (已拥有表单生成器)",
    "Form Builders": "GoZen Forms.Ai (已拥有高转化表单生成器)",
    "AI Voice": "ElevenLabs + EaseUS VoiceWave (已拥有顶级语音克隆与 TTS 技能)",
    "Voice & Dictation": "Letterly (已拥有语音备忘与录音转化工具)",
    "Virtual Events": "GoBrunch (已拥有虚拟会议与活动空间终身资产)",
    "Website Analytics": "GA4 / GTM / Cromojo / 本地 gtm-agent + google-analytics-ops 技能",
    "Data & Reporting": "Logic Sheet + Power Formulas + 本地研发环境图表库",
    "Paid Ads & Retargeting": "Adsbot + BetterLinks + Taku (已拥有广告监控与独立短链像素)",
    "Photo Editing": "WeShop AI + SellerPic + Topaz Photo AI (本地商业视觉工具链)",
    "Design Tools": "本地 Figma + Design Tokens + SVG Generator (无需消费低端套版工具)",
    "Templates & Fonts": "非高杠杆软件资产（纯模板/字库素材包，坚决不买）",
    "Business Courses": "非软件资产（商业/营销课程教材，坚决不买）",
    "Skills & Learning": "非软件资产（教程与技巧指南，坚决不买）",
    "Cookie Consent": "WordPress 原生合规插件 / Klaro 本地脚本（无需第三方付费 SaaS）",
    "VPN & Privacy": "1Password + 专属代理节点集群（无需第三方链接分享工具）",
    "AI Notetakers": "Letterly (已购终身语音资产) + 本地 transcribe-media / Whisper 技能",
    "Lead Capture & Forms": "Taku (已拥有弹窗中心) + GoZen Forms.Ai + SendFox 邮件列表",
    "Email & Inbox Management": "1Password Masked Email + Cloudflare Email Routing + 本地 email-ops 技能",
    "Web Scraping": "ZeroWork (已购终身 RPA) + 本地 ultra-low-cost-scraper 智能体套件",
    "SEO": "Squirrly SEO + Cromojo (已拥有 AI SEO 终身版与自动收录) + 本地 ai-seo 技能",
    "Tab Management": "本地浏览器原生能力 / OneTab / 智能体工作区",
    "Books": "FlipBooklets (已拥有电子翻页书与发布工具链) / 本地 Markdown 电子书管线",
    "Content Strategy": "本地 NewType / Luogen 智能体写作与调研套件",
    "No-Code Automation": "Albato + n8n + ZeroWork (已拥有 134+ 自动化流与 RPA 编排)",
    "E-Signatures & Legal": "Nutrient DWS (nutrient-document-processing 技能) + 本地合规签名",
    "crm": "FluentCRM + Clodura.AI (已拥有深度自托管 CRM 与 B2B 获客中枢)",
    "CRM": "FluentCRM + Clodura.AI",
    "email-sms-marketing": "SendFox + Encharge (已拥有邮件营销与自动化旅程全套资产)",
    "Email Marketing": "SendFox + Encharge",
    "chatbots-ai-agents": "CX Genie + Zernio (已拥有 AI 客服聊天机器人与多渠道通信底座)",
    "Chatbots": "CX Genie + Zernio",
    "ai-agents": "CX Genie + Zernio (已拥有 AI 客服聊天机器人与多渠道通信底座)",
    "AI Agents": "CX Genie + Zernio",
    "seo-analytics": "Squirrly SEO + Cromojo (已拥有 AI SEO 终身版与自动收录) + 本地 ai-seo 技能",
    "content-marketing": "本地 NewType / Luogen + Claude / Gemini 智能体创作中枢",
    "AI Writing & Copywriting": "本地 NewType / Luogen + Claude / Gemini 智能体创作中枢",
    "customer-support": "CX Genie + Taku (已拥有客服机器人与全渠道触达中心)",
    "ecommerce": "Zylvie + WooCommerce / ShopEngine Plus (已拥有独立结账与全套商城构建器)",
    "Influencer & UGC": "EezyCollab (已拥有激活终身资产: 红人发现与合作管理)",
}


def classification_slug(value: Any) -> str:
    """Slug form shared by catalog labels and taxonomy keys.

    "Chatbots & AI Agents" (catalog/SQLite) and "chatbots-ai-agents" (site taxonomy)
    must resolve to the same key, otherwise the full scan and `explain` disagree.
    """
    return re.sub(r"[^a-z0-9]+", "-", str(value or "").lower()).strip("-")


def classification_keys(value: Any) -> List[str]:
    """Ordered, de-duplicated lookup candidates: original, lowercase, slug."""
    raw = str(value or "").strip()
    if not raw:
        return []
    keys: List[str] = []
    for key in (raw, raw.lower(), classification_slug(raw)):
        if key and key not in keys:
            keys.append(key)
    return keys


def lookup_classification(value: Any, table: Dict[str, Any]) -> Optional[Tuple[str, Any]]:
    """Finds `value` in a classification-keyed table by original, lowercase or slug form.

    Exact keys win over normalized ones, so a table holding both "crm" and "CRM"
    keeps returning the entry the caller literally named. Returns (matched_key, entry).
    """
    candidates = classification_keys(value)
    if not candidates:
        return None
    for key in candidates:
        if key in table:
            return key, table[key]
    by_lower: Dict[str, str] = {}
    by_slug: Dict[str, str] = {}
    for table_key in table:
        by_lower.setdefault(str(table_key).lower(), table_key)
        by_slug.setdefault(classification_slug(table_key), table_key)
    for key in candidates:
        table_key = by_lower.get(key) or by_slug.get(key)
        if table_key is not None:
            return table_key, table[table_key]
    return None


def classification_matches_any(value: Any, labels: Any) -> bool:
    """True when `value` names any of `labels` under the same normalization as lookup_classification."""
    slug = classification_slug(value)
    if not slug:
        return False
    return any(classification_slug(label) == slug for label in (labels or []))

# Low-value or non-software junk indicators
NON_SOFTWARE_PATTERNS = [
    r"\bcanva\b",
    r"\btemplates?\b",
    r"\bbundle\b",
    r"\bcourse\b",
    r"\bebook\b",
    r"\bmarketing plan\b",
    r"\bfonts?\b",
    r"\billustrations?\b",
    r"\bprompts?\b",
    r"\bguide\b",
    r"\bchecklist\b",
    r"\bswipe file\b",
    r"\bworksheet\b",
    r"\bnotion-style\b",
    r"\bnotion template\b",
    r"\bmba\b",
    r"\bmasterclass\b",
    r"\btraining\b",
    r"\blearn how to\b",
]


class AssetKnowledgeBase:
    """Loads and indexes owned software assets from knowledge base."""

    def __init__(self, assets_file: Path = DEFAULT_ASSETS_MD):
        self.assets_file = Path(assets_file)
        self.tools: List[Dict[str, Any]] = []
        self.tool_names: Set[str] = set()
        self.normalized_names: Set[str] = set()
        self._load()

    def _load(self):
        if not self.assets_file.exists():
            return

        content = self.assets_file.read_text(encoding="utf-8")
        pattern = re.compile(r"^###\s+([^\n]+)\n(.*?)(?=^###|\Z)", re.MULTILINE | re.DOTALL)
        for title_raw, body in pattern.findall(content):
            name = title_raw.strip()
            # Clean name (remove extra markdown / subtitles)
            clean_name = re.sub(r"\(.*?\)", "", name)
            for sep in [" - ", " – ", " — "]:
                clean_name = clean_name.split(sep)[0]
            clean_name = clean_name.strip()
            status = "unknown"
            if "🟢" in body or "activated" in body.lower() or "redeemed" in body.lower():
                status = "active"
            elif "🔴" in body or "expired" in body.lower():
                status = "expired"

            desc_match = re.search(r"\*\*Description:\*\*\s*([^\n]+)", body)
            desc = desc_match.group(1).strip() if desc_match else ""

            self.tools.append({
                "raw_name": name,
                "clean_name": clean_name,
                "status": status,
                "description": desc,
            })
            self.tool_names.add(clean_name.lower())
            self.normalized_names.add(re.sub(r"[^a-z0-9]", "", clean_name.lower()))

    def is_owned(self, product_name: str, slug: str) -> Optional[str]:
        """Checks if a deal is already owned by name or slug using word-boundary tokens."""
        name_tokens = set(re.findall(r"[a-z0-9]+", product_name.lower()))
        slug_tokens = set(re.findall(r"[a-z0-9]+", slug.lower()))
        combined_tokens = name_tokens.union(slug_tokens)

        norm_name = re.sub(r"[^a-z0-9]", "", product_name.lower())
        norm_slug = re.sub(r"[^a-z0-9]", "", slug.lower())

        for tool in self.tools:
            tool_clean = tool["clean_name"].lower()
            tool_tokens = re.findall(r"[a-z0-9]+", tool_clean)
            tool_norm = "".join(tool_tokens)

            if not tool_norm:
                continue

            # Exact match on full normalized name or slug
            if tool_norm == norm_name or tool_norm == norm_slug:
                return f"{tool['clean_name']} (已购资产，状态: {tool['status']})"

            # Single short token (e.g. 'late', 'taku', 'minvo'): must match an exact token
            if len(tool_tokens) == 1:
                t = tool_tokens[0]
                if len(t) < 3:
                    if t == norm_name or t == norm_slug:
                        return f"{tool['clean_name']} (已购资产，状态: {tool['status']})"
                elif len(t) <= 4:
                    if t in combined_tokens:
                        return f"{tool['clean_name']} (已购资产，状态: {tool['status']})"
                else:
                    if t in combined_tokens or tool_norm in norm_slug:
                        return f"{tool['clean_name']} (已购资产，状态: {tool['status']})"
            else:
                # Multi-word tool name: check if all non-stop tokens match
                if all(t in combined_tokens for t in tool_tokens if len(t) > 2):
                    return f"{tool['clean_name']} (已购资产，状态: {tool['status']})"

        return None



def load_evaluated_skip_decisions(purchases_md: Path = DEFAULT_PURCHASES_MD) -> Dict[str, Dict[str, str]]:
    """Loads explicit evaluated SKIP / REFUND decisions from 2nd Brain appsumo_purchases.md."""
    if not purchases_md or not purchases_md.exists():
        return {}
    content = purchases_md.read_text(encoding="utf-8")
    decisions: Dict[str, Dict[str, str]] = {}
    heading_re = re.compile(
        r"^###\s+([^\n]+?)\s*\([^)]*appsumo\.com/products/([a-z0-9-]+)[^)]*\)\s*[—–-]+\s*\*\*\s*((?:REFUND\s*/\s*)?SKIP(?:\s*\([^)]*\))?|REFUND(?:\s*\([^)]*\))?)\s*\*\*",
        re.MULTILINE | re.IGNORECASE,
    )
    for name_raw, slug_raw, verdict_raw in heading_re.findall(content):
        slug = slug_raw.strip().lower()
        decisions[slug] = {
            "name": name_raw.strip(),
            "slug": slug,
            "verdict": verdict_raw.strip(),
        }
    return decisions


def _deal_has_software_classification(deal: Dict[str, Any]) -> bool:
    """Return only the objective software classification fact for AI-pool export."""
    raw = deal.get("raw_json")
    raw_obj: Dict[str, Any] = {}
    if isinstance(raw, str) and raw.strip():
        try:
            parsed = json.loads(raw)
            if isinstance(parsed, dict):
                raw_obj = parsed
        except (TypeError, ValueError, json.JSONDecodeError):
            pass
    explicit = raw_obj.get("is_software", deal.get("is_software"))
    if explicit is False or str(explicit).lower() in {"false", "0", "no"}:
        return False
    category = classification_slug(deal.get("category"))
    subcategory = str(deal.get("subcategory") or "").strip().lower()
    listing_type = classification_slug(deal.get("listing_type"))
    if category in {classification_slug(item) for item in NON_SOFTWARE_CATEGORIES}:
        return False
    if subcategory in {item.lower() for item in NON_SOFTWARE_SUBCATEGORIES}:
        return False
    if listing_type == "freebie":
        return False
    # Missing taxonomy is not evidence of software. Fail closed for a factual pool.
    return bool(category or subcategory) and category not in {"", "unknown", "other"}


def load_latest_complete_snapshot(db_path: Path = DEFAULT_APPSUMO_DB) -> Tuple[List[Dict[str, Any]], Dict[str, Any]]:
    """Read one immutable latest catalog snapshot from SQLite in a read-only transaction."""
    db_path = Path(db_path).expanduser()
    if not db_path.exists():
        raise FileNotFoundError(f"AppSumo SQLite snapshot not found: {db_path}")
    uri = f"file:{db_path}?mode=ro"
    conn = sqlite3.connect(uri, uri=True)
    conn.row_factory = sqlite3.Row
    try:
        conn.execute("PRAGMA query_only = ON")
        conn.execute("BEGIN")
        latest_row = conn.execute("SELECT MAX(snapshot_at) AS snapshot_at FROM deals").fetchone()
        snapshot_at = latest_row["snapshot_at"] if latest_row else None
        if not snapshot_at:
            raise ValueError("AppSumo SQLite snapshot contains no deals")
        rows = conn.execute(
            "SELECT slug,id,name,url,price,original_price,plus_price,is_free,listing_type,"
            "codes_remaining,percent_claimed,start_date,end_date,timer_reason,review_count,"
            "average_rating,category,deal_group,raw_json,card_description,value_prop,best_for,"
            "alternative_to,integrations,subcategory,snapshot_at "
            "FROM deals WHERE snapshot_at = ? ORDER BY slug",
            (snapshot_at,),
        ).fetchall()
        snapshot_count = len(rows)
        expected_count = snapshot_count
        if conn.execute(
            "SELECT 1 FROM sqlite_master WHERE type='table' AND name='deal_snapshots'"
        ).fetchone():
            expected_count = int(conn.execute(
                "SELECT COUNT(*) FROM deal_snapshots WHERE snapshot_at = ?", (snapshot_at,)
            ).fetchone()[0] or 0)
        has_snapshot_manifest = bool(conn.execute(
            "SELECT 1 FROM sqlite_master WHERE type='table' AND name='deal_snapshots'"
        ).fetchone())
        complete = snapshot_count > 0 and (
            (has_snapshot_manifest and expected_count > 0 and expected_count == snapshot_count)
            or (not has_snapshot_manifest)
        )
        deals = [dict(row) for row in rows]
        conn.commit()
        return deals, {
            "snapshot_at": snapshot_at,
            "row_count": snapshot_count,
            "expected_row_count": expected_count,
            "complete": complete,
            "db_path": str(db_path),
        }
    finally:
        conn.close()


def load_purchased_asset_facts(db_path: Path = DEFAULT_APPSUMO_DB) -> Dict[str, Set[str]]:
    """Load non-refunded buyer products as objective ownership facts."""
    db_path = Path(db_path).expanduser()
    if not db_path.exists():
        return {"slugs": set(), "names": set()}
    conn = sqlite3.connect(f"file:{db_path}?mode=ro", uri=True)
    try:
        try:
            rows = conn.execute(
                "SELECT name,slug,status,is_refunded FROM products "
                "WHERE COALESCE(is_refunded, 0) = 0 AND lower(COALESCE(status,'')) <> 'refunded'"
            ).fetchall()
        except sqlite3.OperationalError:
            # Older fixture snapshots may predate the explicit refund column.
            rows = conn.execute(
                "SELECT name,slug,status FROM products "
                "WHERE lower(COALESCE(status,'')) <> 'refunded'"
            ).fetchall()
        return {
            "slugs": {str(row[1]).strip().lower() for row in rows if row[1]},
            "names": {str(row[0]).strip().lower() for row in rows if row[0]},
        }
    except sqlite3.Error as exc:
        raise RuntimeError(f"buyer ownership facts unavailable: {exc}") from exc
    finally:
        conn.close()


def _blacklist_hits(deal: Dict[str, Any], blacklist: List[str]) -> List[str]:
    haystack = " ".join(str(deal.get(key) or "") for key in ("name", "slug", "category", "subcategory")).lower()
    return [item for item in blacklist if item and item.lower() in haystack]


def export_ai_pool(
    db_path: Path = DEFAULT_APPSUMO_DB,
    purchases_md: Path = DEFAULT_PURCHASES_MD,
    directives: Optional[Dict[str, Any]] = None,
) -> Dict[str, Any]:
    """Export an objective candidate pool without running legacy Rules 2–7."""
    deals, snapshot = load_latest_complete_snapshot(db_path)
    directives = directives or {}
    human_zone_available = bool(directives.get("has_human_zone") or directives.get("raw_directives_found"))
    blacklist = [str(item).strip() for item in (directives.get("blacklist") or []) if str(item).strip()]
    evaluated_skips = load_evaluated_skip_decisions(purchases_md)
    counts = {"snapshot_rows": len(deals), "non_software": 0, "purchased": 0, "evaluated_skip_refund": 0, "zone1_blacklist": 0}
    try:
        purchased = load_purchased_asset_facts(db_path)
    except RuntimeError as exc:
        return {
            "schema_version": "appsumo.ai_pool.v1",
            "status": "blocked_purchase_facts_unavailable",
            "snapshot": snapshot,
            "zone1_human_instruction": "买家已购事实不可验证，候选池已安全留空。",
            "zone1": {"status": "available" if human_zone_available else "unavailable", "blacklist": blacklist},
            "filters": counts,
            "candidates": [],
            "blocked_reason": str(exc),
        }
    candidates: List[Dict[str, Any]] = []

    if not snapshot.get("complete"):
        return {
            "schema_version": "appsumo.ai_pool.v1",
            "status": "blocked_incomplete_snapshot",
            "snapshot": snapshot,
            "zone1_human_instruction": "Zone 1 人类指令仅供读取，未写入任何内容。",
            "zone1": {"status": "available" if human_zone_available else "unavailable", "blacklist": blacklist},
            "filters": counts,
            "candidates": [],
        }
    if not human_zone_available:
        return {
            "schema_version": "appsumo.ai_pool.v1",
            "status": "blocked_zone1_unavailable",
            "snapshot": snapshot,
            "zone1_human_instruction": "未能读取 Notion Zone 1 人类指令，候选池已安全留空。请先提供可读的协同中枢访问。",
            "zone1": {"status": "unavailable", "blacklist": []},
            "filters": counts,
            "candidates": [],
        }

    for deal in deals:
        slug = str(deal.get("slug") or "").strip().lower()
        name = str(deal.get("name") or "").strip()
        if not _deal_has_software_classification(deal):
            counts["non_software"] += 1
            continue
        if slug in purchased["slugs"] or name.lower() in purchased["names"]:
            counts["purchased"] += 1
            continue
        if slug in evaluated_skips:
            counts["evaluated_skip_refund"] += 1
            continue
        hits = _blacklist_hits(deal, blacklist)
        if hits:
            counts["zone1_blacklist"] += 1
            continue
        candidates.append({
            "id": deal.get("id"), "slug": slug, "name": name,
            "url": f"https://appsumo.com{deal.get('url') or f'/products/{slug}/'}",
            "price": deal.get("price"), "original_price": deal.get("original_price"),
            "category": deal.get("category"), "subcategory": deal.get("subcategory"),
            "listing_type": deal.get("listing_type"), "is_free": bool(deal.get("is_free")),
            "review_count": deal.get("review_count"), "average_rating": deal.get("average_rating"),
            "snapshot_at": snapshot["snapshot_at"],
        })
    return {
        "schema_version": "appsumo.ai_pool.v1",
        "status": "ready",
        "snapshot": snapshot,
        "zone1_human_instruction": "Zone 1 人类指令由用户维护。本次只读取 Wishlist/Blacklist/Newly Acquired/Feedback，绝不覆盖。",
        "zone1": {
            "status": "available",
            "wishlist": directives.get("wishlist") or [],
            "blacklist": blacklist,
            "new_assets": directives.get("new_assets") or [],
            "feedback": directives.get("feedback") or [],
        },
        "filters": counts,
        "candidates": candidates,
    }


def build_ai_verdict_notion_blocks(payload: Dict[str, Any]) -> List[Dict[str, Any]]:
    """Build Zone 2/3-only blocks for a user/AI verdict handoff."""
    decisions = payload.get("decisions") or payload.get("verdicts") or payload.get("candidates") or []
    if not isinstance(decisions, list):
        raise ValueError("AI verdict JSON must contain a list under decisions, verdicts, or candidates")
    lines = []
    for item in decisions:
        if not isinstance(item, dict):
            raise ValueError("Each AI verdict must be an object")
        slug = str(item.get("slug") or item.get("canonical_id") or "").strip()
        verdict = str(item.get("verdict") or item.get("decision") or "UNSET").strip().upper()
        if not slug or verdict not in {"BUY", "SKIP", "WATCH", "REFUND", "UNSET"}:
            raise ValueError(f"Invalid AI verdict item: {item!r}")
        reason = str(item.get("reason") or item.get("rationale") or "").strip()
        lines.append(f"• {slug}: {verdict}{(' — ' + reason) if reason else ''}")
    summary = f"🤖 AppSumo AI Pool Verdict ({datetime.datetime.now(datetime.timezone.utc).isoformat()})"
    return [
        {"object": "block", "type": "heading_2", "heading_2": {"rich_text": [{"type": "text", "text": {"content": summary}}]}},
        {"object": "block", "type": "callout", "callout": {"icon": {"type": "emoji", "emoji": "🧭"}, "rich_text": [{"type": "text", "text": {"content": f"AI 判决仅写入 Zone 2/3，Zone 1 人类指令原样保留。共 {len(lines)} 条。"}}]}},
        *[{"object": "block", "type": "bulleted_list_item", "bulleted_list_item": {"rich_text": [{"type": "text", "text": {"content": line}}]}} for line in lines],
    ]


def apply_ai_verdict(
    verdict_path: Path,
    notion_page_id: str = DEFAULT_NOTION_PAGE_ID,
    token: Optional[str] = None,
) -> Dict[str, Any]:
    """Optionally write AI verdicts through the existing Zone 2/3 Notion owner."""
    payload = json.loads(Path(verdict_path).read_text(encoding="utf-8"))
    if not isinstance(payload, dict):
        raise ValueError("AI verdict JSON root must be an object")
    blocks = build_ai_verdict_notion_blocks(payload)
    result = {"status": "prepared", "notion_synced": False, "zone1_protected": True, "verdict_count": len(blocks) - 2}
    if not notion_page_id:
        result["status"] = "skipped_no_notion_page"
        return result
    if not token:
        token = os.getenv("NOTION_TOKEN") or os.getenv("NOTION_API_KEY")
    if not token:
        env_path = Path.home() / ".gemini/antigravity/skills/notion-mcp-connector/.env"
        if env_path.exists():
            for line in env_path.read_text(encoding="utf-8").splitlines():
                if line.startswith("NOTION_TOKEN=") or line.startswith("NOTION_API_KEY="):
                    token = line.split("=", 1)[1].strip().strip("\"'")
                    break
    if not token:
        result["status"] = "skipped_missing_notion_token"
        return result
    result["notion_synced"] = bool(sync_co_maintained_notion_doc(
        page_id=notion_page_id,
        title="AppSumo AI Pool Verdict",
        new_agent_blocks=blocks,
        directives={"has_human_zone": True},
        token=token,
    ))
    result["status"] = "applied" if result["notion_synced"] else "notion_sync_failed"
    return result


class DealAuditor:
    """Evaluates AppSumo deals against owned assets and capability needs."""

    def __init__(
        self,
        kb: AssetKnowledgeBase,
        user_directives: Optional[Dict[str, Any]] = None,
        evaluated_skips: Optional[Dict[str, Dict[str, str]]] = None,
    ):
        self.kb = kb
        self.user_directives = user_directives or {}
        self.user_blacklist = [k.lower().strip() for k in (self.user_directives.get("blacklist") or []) if k.strip()]
        self.user_new_assets = [k.lower().strip() for k in (self.user_directives.get("new_assets") or []) if k.strip()]
        self.user_wishlist = [k.lower().strip() for k in (self.user_directives.get("wishlist") or []) if k.strip()]
        self.evaluated_skips = {k.lower().strip(): v for k, v in (evaluated_skips or {}).items()}

    def audit_deal_steps(self, deal: Dict[str, Any]) -> Dict[str, Any]:
        """
        Authoritative single-source-of-truth audit engine.
        Evaluates a deal through every rule and records a detailed step-by-step trace.
        """
        name = deal.get("name") or ""
        slug = deal.get("slug") or ""
        is_unresolved = bool(deal.get("is_unresolved"))
        is_free = bool(deal.get("is_free"))
        raw_price = deal.get("price")
        price = float(raw_price) if raw_price is not None else 0.0
        orig_price = float(deal.get("original_price") or 0.0)
        rating = float(deal.get("average_rating") or 0.0)
        reviews = int(deal.get("review_count") or 0)
        desc = deal.get("card_description") or ""
        subcategory = deal.get("subcategory") or ""
        category = deal.get("category") or ""
        alt_to = [a.lower().strip() for a in (deal.get("alternative_to") or [])]
        canonical_id = f"appsumo:{slug}" if slug else f"appsumo:{deal.get('id', '')}"

        steps: List[Dict[str, Any]] = []

        def _verdict(
            recommended: bool,
            triggered_rule: str,
            reason: str,
            replacement: Optional[str] = None,
            score: float = 0.0,
        ) -> Dict[str, Any]:
            return {
                "deal": {
                    "id": deal.get("id"),
                    "name": name,
                    "slug": slug,
                    "canonical_id": canonical_id,
                    "price": price,
                    "original_price": orig_price,
                    "rating": rating,
                    "reviews": reviews,
                    "category": category,
                    "subcategory": subcategory,
                    "alternative_to": alt_to,
                    "url": f"https://appsumo.com{deal.get('url', '')}",
                    "card_description": desc,
                    "is_unresolved": is_unresolved,
                },
                "should_recommend": recommended,
                "verdict": "RECOMMENDED" if recommended else "REJECTED",
                "triggered_rule": triggered_rule,
                "reason": reason,
                "replacement": replacement,
                "score": score,
                "steps": steps,
            }

        text_to_check = re.sub(r"[-_]", " ", f"{name} {desc} {subcategory} {category}").lower()

        # Step 0A: User Blacklist Veto (Cloud Co-maintained Doc Directives)
        name_low = name.lower()
        slug_low = slug.lower()
        for bkw in self.user_blacklist:
            bkw_norm = re.sub(r"[-_]", " ", bkw).strip()
            if (
                bkw in text_to_check
                or bkw_norm in text_to_check
                or bkw in name_low
                or bkw in slug_low
                or (len(name_low) >= 4 and name_low in bkw)
                or (len(slug_low) >= 4 and slug_low in bkw)
            ):
                steps.append({
                    "step": 0,
                    "rule_name": "User Blacklist Veto",
                    "status": "HIT",
                    "detail": f"命中云端协同文档人工黑名单禁令: 「{bkw}」",
                })
                return _verdict(
                    False,
                    "Rule 0A (云端协同文档人工黑名单禁令)",
                    f"命中云端协同文档人工黑名单禁令: 「{bkw}」，明确不建议采购",
                )

        # Step 0B: User Declared Owned Assets (Cloud Co-maintained Doc Directives)
        for nakw in self.user_new_assets:
            nakw_norm = re.sub(r"[-_]", " ", nakw).strip()
            if (
                nakw in name_low
                or nakw in slug_low
                or nakw_norm in name_low
                or nakw in text_to_check
                or (len(name_low) >= 4 and name_low in nakw)
                or (len(slug_low) >= 4 and slug_low in nakw)
            ):
                steps.append({
                    "step": 0,
                    "rule_name": "User Declared Owned Asset",
                    "status": "HIT",
                    "detail": f"已在云端协同文档标记为已拥有资产: 「{nakw}」",
                })
                return _verdict(
                    False,
                    "Rule 0B (云端协同文档新购资产对账)",
                    f"已在云端协同文档标记为已拥有资产: 「{nakw}」，无需重复购置",
                    replacement=nakw,
                )

        # Step 0: Free / Lead magnet / $0 items
        if is_unresolved:
            steps.append({
                "step": 0,
                "rule_name": "Free / Lead Magnet Filter",
                "status": "SKIP",
                "detail": "标的未在在售目录中解析，跳过免费品排查并继续对账已购底册与规则",
            })
        elif is_free or price <= 0:
            steps.append({
                "step": 0,
                "rule_name": "Free / Lead Magnet Filter",
                "status": "HIT",
                "detail": f"免费引流品或 $0 标的 (${price:.2f})，非高价值商业软件采购需求",
            })
            return _verdict(False, "Rule 0 (免费引流品排查)", "属于免费引流品/公开营销教材，非软件采购需求")
        else:
            steps.append({
                "step": 0,
                "rule_name": "Free / Lead Magnet Filter",
                "status": "PASS",
                "detail": f"有效付费商业软件 (${price:.2f})",
            })

        # Step 1: Exact or token ownership check
        owned_match = self.kb.is_owned(name, slug)
        if owned_match:
            steps.append({
                "step": 1,
                "rule_name": "Owned Asset Match",
                "status": "HIT",
                "detail": f"已拥有该资产: {owned_match}",
            })
            return _verdict(False, "Rule 1 (已购资产底册对账)", f"已拥有该资产: {owned_match}", replacement=owned_match)
        steps.append({
            "step": 1,
            "rule_name": "Owned Asset Match",
            "status": "PASS",
            "detail": f"未在 {len(self.kb.tools)} 款已购 SaaS 资产底册中直接命中",
        })

        # Step 1b: 2nd Brain Prior Evaluated SKIP / REFUND Archive
        skip_hit = self.evaluated_skips.get(slug_low)
        if skip_hit:
            verdict_label = skip_hit.get("verdict") or "SKIP"
            steps.append({
                "step": 1,
                "rule_name": "Evaluated Skip Archive (2nd Brain)",
                "status": "HIT",
                "detail": f"已在 appsumo_purchases.md 实证评估为 {verdict_label}",
            })
            return _verdict(
                False,
                "Rule 1b (2nd Brain 已评估跳过档案)",
                f"已在 2nd Brain 实证评估为 {verdict_label}，无需重复推荐",
            )

        # Step 2: Competitor overlap (with Primary-Capability Gap Exemption check)
        gap_exemption = None
        for alt in alt_to:
            for gap_key, gap_meta in GAP_EXEMPT_COMPETITORS.items():
                if gap_key in alt:
                    gap_exemption = gap_meta
                    break
            if gap_exemption:
                break

        matched_comp = None
        comp_replacement = None
        for alt in alt_to:
            if gap_exemption and any(ex in alt for ex in gap_exemption["exempt_co_alternatives"]):
                continue
            for comp_key, owned_rep in COMPETITOR_TO_OWNED_ASSET.items():
                if comp_key in alt:
                    matched_comp = alt
                    comp_replacement = owned_rep
                    break
            if matched_comp:
                break

        if matched_comp:
            steps.append({
                "step": 2,
                "rule_name": "Competitor Overlap (alternative_to)",
                "status": "HIT",
                "detail": f"宣称替代 {matched_comp.title()}，与本地「{comp_replacement}」重叠",
            })
            return _verdict(
                False,
                "Rule 2 (竞品标的对账与轮子去重)",
                f"与现有资产重叠: 宣称替代 {matched_comp.title()}，已被本地「{comp_replacement}」覆盖",
                replacement=comp_replacement,
            )
        if gap_exemption:
            steps.append({
                "step": 2,
                "rule_name": "Competitor Overlap (Primary Capability Gap Differentiation)",
                "status": "PASS",
                "detail": f"精准识别核心能力差: 定位为「{gap_exemption['niche_label']}」，豁免宽泛社媒排期标签误杀 ({gap_exemption['existing_boundary_note']})",
            })
        else:
            steps.append({
                "step": 2,
                "rule_name": "Competitor Overlap (alternative_to)",
                "status": "PASS",
                "detail": "未命中既有轮子竞品替代词",
            })

        # Step 3: Saturated Subcategory & Category
        exempt_labels = gap_exemption["exempt_subcategories"] if gap_exemption else []
        saturated_sub = lookup_classification(subcategory, SATURATED_SUBCATEGORIES)
        saturated_cat = lookup_classification(category, SATURATED_SUBCATEGORIES)
        if gap_exemption and (
            classification_matches_any(subcategory, exempt_labels)
            or classification_matches_any(category, exempt_labels)
        ):
            steps.append({
                "step": 3,
                "rule_name": "Saturated Classification (Primary Capability Gap Exemption)",
                "status": "PASS",
                "detail": f"分类「{category} / {subcategory}」虽已有排期工具 (Zernio/AdaptlyPost)，但本品填补「{gap_exemption['niche_label']}」真实空白",
            })
        elif saturated_sub:
            rep = saturated_sub[1]
            steps.append({
                "step": 3,
                "rule_name": "Saturated Subcategory",
                "status": "HIT",
                "detail": f"所属子分类「{subcategory}」已饱和覆盖: {rep}",
            })
            return _verdict(
                False,
                "Rule 3 (饱和分类拦截)",
                f"所属分类「{subcategory}」已被既有资产饱和覆盖: {rep}",
                replacement=rep,
            )
        elif saturated_cat:
            rep = saturated_cat[1]
            steps.append({
                "step": 3,
                "rule_name": "Saturated Category",
                "status": "HIT",
                "detail": f"所属主分类「{category}」已饱和覆盖: {rep}",
            })
            return _verdict(
                False,
                "Rule 3 (饱和分类拦截)",
                f"所属分类「{category}」已被既有资产饱和覆盖: {rep}",
                replacement=rep,
            )
        else:
            steps.append({
                "step": 3,
                "rule_name": "Saturated Classification",
                "status": "PASS",
                "detail": f"分类「{category} / {subcategory}」尚未饱和",
            })

        # Step 4: Domain & Capability deduplication against specific owned tools
        text_to_check = re.sub(r"[-_]", " ", f"{name} {desc} {subcategory} {category}").lower()

        # Google Sheets AI add-ons
        if ("sheet" in text_to_check or "spreadsheet" in text_to_check) and ("ai" in text_to_check or "formula" in text_to_check):
            rep = "Logic Sheet + Power Formulas (已拥有表格增强终身资产)"
            steps.append({"step": 4, "rule_name": "Domain Capability", "status": "HIT", "detail": "Google 表格 AI 增强插件: " + rep})
            return _verdict(False, "Rule 4 (垂直领域与能力去重)", "Google 表格 AI 增强插件: 已拥有「Logic Sheet」+「Power Formulas」终身资产，无需重复购置", replacement=rep)

        # WooCommerce shop builders
        if "woo" in text_to_check and ("shop" in text_to_check or "elementor" in text_to_check or "lentor" in text_to_check):
            rep = "ShopEngine Plus Exclusive (已拥有 WooCommerce 全套构建器)"
            steps.append({"step": 4, "rule_name": "Domain Capability", "status": "HIT", "detail": "WooCommerce 构建器: " + rep})
            return _verdict(False, "Rule 4 (垂直领域与能力去重)", "WooCommerce 电商模版与构建器: 已拥有「ShopEngine Plus Exclusive」终身资产，无需重复购置", replacement=rep)

        # WordPress blog post internal linking & related content plugins (Architectural mismatch: blogs are BuildFast / Next.js SSG, WP posts drafted)
        if ("internal link" in text_to_check or "related content" in text_to_check or "related post" in text_to_check) and (
            "wordpress" in text_to_check or "wp" in text_to_check or "gutenberg" in text_to_check or "plugin" in text_to_check
        ):
            rep = "BuildFast + Notion SSOT + 本地 seo-copilot (所有生产博客已全量迁移至 BuildFast/Next.js，WP 原生 Post 已全量下架归档)"
            steps.append({"step": 4, "rule_name": "Domain Capability", "status": "HIT", "detail": "WordPress 博客文章内链与推荐插件 (架构不匹配): " + rep})
            return _verdict(
                False,
                "Rule 4 (垂直领域与能力去重)",
                "WordPress 博客文章内链与推荐插件: 生产博客 (worldinspirelab, glintmuse, carradiocodes, xinchaovi, globalgrowthco) 已全量由 Notion + BuildFast (Next.js SSG) 承载，WordPress 原生文章已全量归档下架；WP 插件无法运行于 BuildFast/Next.js 边缘架构，存在根本架构不匹配",
                replacement=rep,
            )

        # Client portal / file transfer
        if "client management" in subcategory.lower() or "file transfer" in text_to_check or "client portal" in text_to_check:
            rep = "Skillplate (数字交付枢纽) + Cloudflare/Drive 原生链路"
            steps.append({"step": 4, "rule_name": "Domain Capability", "status": "HIT", "detail": "客户文件交付平台: " + rep})
            return _verdict(False, "Rule 4 (垂直领域与能力去重)", "客户文件交付平台: 已拥有「Skillplate」数字交付枢纽 + Cloudflare/Drive 原生链路", replacement=rep)

        # Native developer toolchain
        if "api client" in text_to_check or "rest client" in text_to_check or "api testing" in text_to_check:
            rep = "原生 Postman / Bruno / curl / OpenAPI 研发工具链"
            steps.append({"step": 4, "rule_name": "Domain Capability", "status": "HIT", "detail": "REST 客户端/API 工具: " + rep})
            return _verdict(False, "Rule 4 (垂直领域与能力去重)", "REST 客户端/API 工具: 本地拥有原生 Postman / Bruno / curl / OpenAPI 研发工具链，无需购置商业 SaaS", replacement=rep)

        if "documentation" in text_to_check and ("api" in text_to_check or "dev" in text_to_check):
            rep = "TypeDoc / Swagger / OpenAPI / NewType 智能体流水线"
            steps.append({"step": 4, "rule_name": "Domain Capability", "status": "HIT", "detail": "文档生成工具: " + rep})
            return _verdict(False, "Rule 4 (垂直领域与能力去重)", "文档生成工具: 本地拥有 TypeDoc / Swagger / OpenAPI / NewType 智能体流水线", replacement=rep)

        # GA4 / GTM / BigQuery automation wrappers
        if ("ga4" in text_to_check or "gtm" in text_to_check or "bigquery" in text_to_check) and (
            "track" in text_to_check or "tag" in text_to_check or "analytics" in text_to_check or "insight" in text_to_check or "report" in text_to_check
        ):
            rep = "gtm-agent + google-analytics-ops 研发技能"
            steps.append({"step": 4, "rule_name": "Domain Capability", "status": "HIT", "detail": "GA4/GTM/BigQuery 监测: " + rep})
            return _verdict(False, "Rule 4 (垂直领域与能力去重)", "GA4/GTM/BigQuery 自动化监测: 本地拥有 gtm-agent、google-analytics-ops 及原生 GCP 研发技能，无需采购低杠杆 SaaS", replacement=rep)

        # QR code & shortlink tools
        if ("qr code" in text_to_check or "qr" in text_to_check) and (
            "generate" in text_to_check or "secure" in text_to_check or "scan" in text_to_check or "link" in text_to_check
        ):
            rep = "SleekBio (已购资产) + BetterLinks (本地短链)"
            steps.append({"step": 4, "rule_name": "Domain Capability", "status": "HIT", "detail": "二维码生成与短链: " + rep})
            return _verdict(False, "Rule 4 (垂直领域与能力去重)", "二维码生成与短链管理: 已拥有「SleekBio」+「BetterLinks」终身资产及本地 SVG/Python 生成工具，无需重复购置", replacement=rep)

        # Retargeting links & bio links
        if "retargeting link" in text_to_check or "custom retargeting" in text_to_check or "bio link" in text_to_check or "link in bio" in text_to_check:
            rep = "SleekBio + BetterLinks"
            steps.append({"step": 4, "rule_name": "Domain Capability", "status": "HIT", "detail": "重定向短链与 Bio 落地页: " + rep})
            return _verdict(False, "Rule 4 (垂直领域与能力去重)", "重定向短链与 Bio 落地页: 已拥有「SleekBio」终身资产 +「BetterLinks」独立短链系统，无需重复购置", replacement=rep)

        # Virtual events / webinar platforms
        if "virtual event" in text_to_check or "virtual conference" in text_to_check or "expo" in text_to_check or "meet-up platform" in text_to_check:
            rep = "GoBrunch (已购终身资产)"
            steps.append({"step": 4, "rule_name": "Domain Capability", "status": "HIT", "detail": "虚拟会议与空间: " + rep})
            return _verdict(False, "Rule 4 (垂直领域与能力去重)", "虚拟会议与活动空间: 已拥有「GoBrunch」终身资产及 Google Meet / Discord / Zoom 原生支持", replacement=rep)

        # Gimmicky AR / 3D model viewers & 360 photo tours (out of domain)
        if (
            "virtual tour" in text_to_check
            or "dollhouse" in text_to_check
            or "matterport" in text_to_check
            or (("3d" in text_to_check or "augmented reality" in text_to_check) and ("model" in text_to_check or "ar" in text_to_check or "qr" in text_to_check or "product" in text_to_check))
        ):
            steps.append({"step": 4, "rule_name": "Domain Capability", "status": "HIT", "detail": "3D/AR 展品与 360 全景看房 (非核心低杠杆套件)"})
            return _verdict(False, "Rule 4 (垂直领域与能力去重)", "3D/AR 展品与 360 全景看房: 属于非核心垂直行业（房产/展厅）低杠杆套件，与当前 AI 智能体及电商研发栈脱节，坚决不买")

        # Chart / Graph embedders
        if ("chart" in text_to_check or "graph" in text_to_check) and (
            "embed" in text_to_check or "spreadsheet" in text_to_check or "flourish" in text_to_check or "json" in text_to_check or "google sheets" in text_to_check
        ):
            rep = "Chart.js / Recharts / Manim + Logic Sheet"
            steps.append({"step": 4, "rule_name": "Domain Capability", "status": "HIT", "detail": "轻量图表嵌入工具: " + rep})
            return _verdict(False, "Rule 4 (垂直领域与能力去重)", "轻量图表嵌入工具: 本地拥有 Chart.js / Recharts / Manim 研发能力与「Logic Sheet」资产，无需购置商业 SaaS", replacement=rep)

        # OCR & text extractors
        if "ocr" in text_to_check or "text sniper" in text_to_check or "textsniper" in text_to_check:
            rep = "macOS 原生 Live Text 实况文本识别"
            steps.append({"step": 4, "rule_name": "Domain Capability", "status": "HIT", "detail": "屏幕 OCR 工具: " + rep})
            return _verdict(False, "Rule 4 (垂直领域与能力去重)", "屏幕 OCR 工具: 系统自带 macOS 原生 Live Text 实况文本识别及本地技能，无需付费购买", replacement=rep)

        # WordPress 301 redirects, broken links
        if ("301 redirect" in text_to_check or "redirect" in text_to_check) and (
            "404" in text_to_check or "broken link" in text_to_check or "wp" in text_to_check or "link" in text_to_check
        ):
            rep = "BetterLinks (已拥有 WordPress 独立短链与重定向高级资产)"
            steps.append({"step": 4, "rule_name": "Domain Capability", "status": "HIT", "detail": "WordPress 重定向与死链监控: " + rep})
            return _verdict(False, "Rule 4 (垂直领域与能力去重)", "WordPress 重定向与死链监控: 已拥有「BetterLinks」终身高级资产 + 原生 Redirection，无需重复购置", replacement=rep)

        # 3D interactive flipbooks and PDF viewers
        if ("flipbook" in text_to_check or "flip book" in text_to_check or "pdf viewer" in text_to_check) and (
            "embed" in text_to_check or "pdf" in text_to_check or "digital booklet" in text_to_check or "book" in text_to_check
        ):
            rep = "FlipBooklets (已拥有终身资产与 Cloudflare Edge Worker 白标网关)"
            steps.append({"step": 4, "rule_name": "Domain Capability", "status": "HIT", "detail": "3D 交互式电子书/翻页书: " + rep})
            return _verdict(False, "Rule 4 (垂直领域与能力去重)", "3D 交互式电子书/翻页书: 已拥有「FlipBooklets」终身资产与 Cloudflare Edge Worker 白标网关，无需重复购置", replacement=rep)

        # Code security scanning, vulnerabilities & secret detection
        if ("security scanning" in text_to_check or "vulnerability" in text_to_check or "vulnerabilities" in text_to_check or "secrets" in text_to_check) and (
            "github repo" in text_to_check or "github" in text_to_check or "code" in text_to_check or "scan" in text_to_check
        ):
            rep = "本地 security-scan + github-ops + security-bounty-hunter 技能及 GitHub 原生 Dependabot/CodeQL"
            steps.append({"step": 4, "rule_name": "Domain Capability", "status": "HIT", "detail": "代码/仓库安全漏洞扫描: " + rep})
            return _verdict(False, "Rule 4 (垂直领域与能力去重)", "代码/仓库安全漏洞与凭证扫描: 本地已拥有「security-scan」+「github-ops」+「security-bounty-hunter」及 GitHub 原生 Dependabot / Secret Scanning / CodeQL，无需付费购买商业 SaaS", replacement=rep)

        # Local dependency graph and context for AI coding agents
        if ("dependency graph" in text_to_check or "context to ai coding" in text_to_check or "precise context to ai" in text_to_check) and (
            "agent" in text_to_check or "code" in text_to_check or "vscode" in text_to_check or "cli" in text_to_check
        ):
            rep = "本地 Graphify-First / GitNexus 智能体代码图谱基础设施"
            steps.append({"step": 4, "rule_name": "Domain Capability", "status": "HIT", "detail": "代码依赖图谱与 Agent 上下文: " + rep})
            return _verdict(False, "Rule 4 (垂直领域与能力去重)", "代码依赖图谱与 Agent 上下文: 本地工作区已原生部署并严格执行「Graphify」+「GitNexus」图谱基础设施，无需额外购置闭源 SaaS", replacement=rep)

        # Multilingual website translation & localization SEO
        if ("translate your website" in text_to_check or "multilingual website" in text_to_check or "120+ languages" in text_to_check or "rank in 120" in text_to_check) or (
            "translate" in text_to_check and ("website" in text_to_check or "languages on google" in text_to_check or "multilipi" in text_to_check)
        ):
            rep = "WordPress 原生多语言架构 + 本地 DeepL/GPT 翻译自动化流水线"
            steps.append({"step": 4, "rule_name": "Domain Capability", "status": "HIT", "detail": "多语言建站与翻译 SEO: " + rep})
            return _verdict(False, "Rule 4 (垂直领域与能力去重)", "多语言建站与翻译 SEO: 现有 WordPress 原生多语言架构与本地 DeepL/GPT 翻译自动化流水线已完全满足需求，无需重复购置", replacement=rep)

        # Stock / Insider / Politician trading trackers
        if ("insider" in text_to_check or "politician" in text_to_check or "whale trade" in text_to_check) and (
            "trades" in text_to_check or "filings" in text_to_check or "signal scoring" in text_to_check
        ):
            steps.append({"step": 4, "rule_name": "Domain Capability", "status": "HIT", "detail": "金融内幕与政客交易追踪 (非核心业务主线)"})
            return _verdict(False, "Rule 4 (垂直领域与能力去重)", "金融内幕与政客交易追踪: 属于股票与金融投机垂直领域，脱离当前 AI 智能体工程与电商核心主线，避免分散注意力与资金消耗")

        # Website floating contact button & widget
        if ("contact button" in text_to_check or "floating contact" in text_to_check or "all-in-one website widget" in text_to_check) or (
            "website widget" in text_to_check and ("leads" in text_to_check or "engagement" in text_to_check or "contact" in text_to_check)
        ):
            rep = "Taku (taku.cool, 已拥有 3 个生产 Space 及 REST API 自动化) + 独立站原生前端组件"
            steps.append({"step": 4, "rule_name": "Domain Capability", "status": "HIT", "detail": "网站全合一联系小部件/悬浮窗: " + rep})
            return _verdict(False, "Rule 4 (垂直领域与能力去重)", "网站全合一联系小部件/悬浮窗: 已拥有「Taku」(taku.cool) 统一触达中心及独立站原生组件，无需重复购置", replacement=rep)

        # B2B Email/Phone Waterfall Discovery & Verification
        if ("verified email and direct phone" in text_to_check or "data waterfall" in text_to_check or "find anyone's verified email" in text_to_check) or (
            "cleanlist" in text_to_check or ("find" in text_to_check and "verify contacts" in text_to_check)
        ):
            rep = "Clodura.AI (已购终身 B2B 获客底座) + Email Checkpoint (已购终身邮箱清洗资产)"
            steps.append({"step": 4, "rule_name": "Domain Capability", "status": "HIT", "detail": "联系人查找与邮箱清洗 Waterfall: " + rep})
            return _verdict(False, "Rule 4 (垂直领域与能力去重)", "联系人查找与邮箱清洗 Waterfall: 已拥有「Clodura.AI」B2B 获客中枢及「Email Checkpoint」退信校验终身资产，无需重复购置", replacement=rep)

        # AI Search Engine Optimization (GEO / AIO)
        if ("optimize your content for ai search" in text_to_check or "ai search engines like" in text_to_check or "perplexity, and google gemini" in text_to_check) or (
            "clickrank" in text_to_check or ("ai search" in text_to_check and "seo" in text_to_check)
        ):
            rep = "本地 ai-seo + seo-geo 研发技能及 Squirrly SEO + Cromojo 终身资产"
            steps.append({"step": 4, "rule_name": "Domain Capability", "status": "HIT", "detail": "AI 搜索优化 (GEO/AIO): " + rep})
            return _verdict(False, "Rule 4 (垂直领域与能力去重)", "AI 搜索优化 (GEO/AIO): 本地已拥有「ai-seo」+「seo-geo」专业技能及「Squirrly SEO」+「Cromojo」终身资产，无需采购商业 SaaS", replacement=rep)

        # All-in-one business software & client portal
        if "all-in-one business software" in text_to_check or "suitedash" in text_to_check:
            rep = "FluentCRM + Baserow/Notion 统一中枢 + Skillplate 交付平台"
            steps.append({"step": 4, "rule_name": "Domain Capability", "status": "HIT", "detail": "一体化企业运营与客户门户: " + rep})
            return _verdict(False, "Rule 4 (垂直领域与能力去重)", "一体化企业运营与客户门户: 已拥有「FluentCRM」+「Baserow/Notion」+「Skillplate」全套交付与客户中枢，无需重复购置", replacement=rep)

        # Visual AI Workspace & Video to Script
        if "visual ai workspace for creators" in text_to_check or "drag in youtube videos" in text_to_check or "poppy ai" in text_to_check:
            rep = "本地 NewType + Letterly + NotebookLM + transcribe-media 智能体流水线"
            steps.append({"step": 4, "rule_name": "Domain Capability", "status": "HIT", "detail": "创作者视觉 AI 工作区: " + rep})
            return _verdict(False, "Rule 4 (垂直领域与能力去重)", "创作者视觉 AI 工作区: 本地已拥有「NewType」+「Letterly」+「NotebookLM」+「transcribe-media」全套智能体流水线，无需高昂溢价采购", replacement=rep)

        # No-code ecommerce OS
        if "no-code ecommerce os" in text_to_check or "scale your online store with 1,500+ native features" in text_to_check:
            rep = "Zylvie (已购独立高转化结算系统) + WooCommerce/ShopEngine Plus 全套商城构建器"
            steps.append({"step": 4, "rule_name": "Domain Capability", "status": "HIT", "detail": "无代码电商独立建站 OS: " + rep})
            return _verdict(False, "Rule 4 (垂直领域与能力去重)", "无代码电商独立建站 OS: 已拥有「Zylvie」高转化结算系统及「WooCommerce」全套构建器，无需额外订阅独立电商系统", replacement=rep)

        steps.append({
            "step": 4,
            "rule_name": "Domain Capability Deduplication",
            "status": "PASS",
            "detail": "通过垂直领域与本地技能能力去重检查",
        })

        # Step 5: Low-value or Non-software asset check
        matched_pat = None
        for pat in NON_SOFTWARE_PATTERNS:
            if re.search(pat, text_to_check):
                if "software" not in text_to_check and "api" not in text_to_check and "platform" not in text_to_check:
                    matched_pat = pat
                    break

        if matched_pat:
            steps.append({
                "step": 5,
                "rule_name": "Software Legitimacy Gate",
                "status": "HIT",
                "detail": f"命中非高杠杆模板/教材规则: {matched_pat}",
            })
            return _verdict(False, "Rule 5 (非高杠杆素材/教材门禁)", f"非高杠杆软件工具 (命中模板/教程/素材库规则: {matched_pat})，坚决不买")

        steps.append({
            "step": 5,
            "rule_name": "Software Legitimacy Gate",
            "status": "PASS",
            "detail": "属于合法软件系统或开发工具，非低杠杆模板教材",
        })

        if is_unresolved:
            steps.append({
                "step": 6,
                "rule_name": "Catalog Metadata Existence",
                "status": "HIT",
                "detail": f"未能在当前 AppSumo 在售目录或本地数据库中找到标的 '{slug}' 的元数据",
            })
            return _verdict(
                False,
                "Rule 6 (标的无法解析或已下架)",
                f"未能在当前 AppSumo 在售目录或本地数据库中找到标的 '{slug}' 的有效元数据，请核对链接",
            )

        # Step 6: Review & Rating quality gate
        if rating < 4.5:
            steps.append({
                "step": 6,
                "rule_name": "Quality Gate (Rating)",
                "status": "HIT",
                "detail": f"评分不足 4.5 ({rating:.2f}⭐️)",
            })
            return _verdict(False, "Rule 6 (评分与口碑门禁)", f"评分不足 4.5 ({rating:.1f}⭐️)，质量门禁未通过")

        if reviews < 10:
            steps.append({
                "step": 6,
                "rule_name": "Quality Gate (Reviews)",
                "status": "HIT",
                "detail": f"评价数量不足 10 条 ({reviews}条)",
            })
            return _verdict(False, "Rule 6 (评分与口碑门禁)", f"评价数量不足 10 条 ({reviews}条)，缺乏充分社区信任验证")

        steps.append({
            "step": 6,
            "rule_name": "Quality Gate (Rating & Reviews)",
            "status": "PASS",
            "detail": f"满足质量门禁要求 ({rating:.2f}⭐️, {reviews} 条评价)",
        })

        # Step 7: Strategic business capability alignment gate
        STRATEGIC_DOMAINS = [
            "ai", "automation", "agent", "llm", "api", "ecommerce", "woocommerce", "shopify",
            "checkout", "seo", "crm", "workflow", "database", "developer", "marketing", "customer"
        ]
        if not any(dom in text_to_check for dom in STRATEGIC_DOMAINS):
            steps.append({
                "step": 7,
                "rule_name": "Strategic Alignment",
                "status": "HIT",
                "detail": "不属于当前核心业务主线 (AI/电商/增长/开发)",
            })
            return _verdict(False, "Rule 7 (战略主线对齐)", "所属领域不属于当前核心业务主线 (AI/电商/增长/开发)，避免分散注意力与不必要支出")

        steps.append({
            "step": 7,
            "rule_name": "Strategic Alignment",
            "status": "PASS",
            "detail": "契合当前核心业务与技术主线",
        })

        # Step 8: High-value capability gap candidate & scoring
        score = 0.0
        score += (rating - 4.0) * 40
        score += min(30.0, reviews * 0.5)
        if 0 < price <= 69:
            score += 20.0
        elif price <= 129:
            score += 10.0

        # Step 8B: User Wishlist Alignment Boost (Cloud Co-maintained Doc Directives)
        matched_wish = None
        for wkw in self.user_wishlist:
            wkw_norm = re.sub(r"[-_]", " ", wkw).strip()
            if (
                wkw in text_to_check
                or wkw_norm in text_to_check
                or wkw in name.lower()
                or wkw in slug.lower()
                or wkw_norm in name.lower()
            ):
                matched_wish = wkw
                score += 50.0
                steps.append({
                    "step": 8,
                    "rule_name": "User Wishlist Alignment",
                    "status": "BOOST",
                    "detail": f"🎯 命中云端协同文档关注意向: 「{wkw}」 (+50.0 分加权)",
                })
                break

        steps.append({
            "step": 8,
            "rule_name": "Candidate Scoring",
            "status": "PASS",
            "detail": f"综合评分: {score:.1f} 分 (评分权重: {(rating-4.0)*40:.1f}, 评价权重: {min(30.0, reviews*0.5):.1f}{f', 意向加权: +50.0' if matched_wish else ''})",
        })

        rec_reason = "通过资产对账与空白能力门禁，属于未拥有的高分软件候选"
        if gap_exemption:
            rec_reason = f"填补「{gap_exemption['niche_label']}」真实能力缺口 ({gap_exemption['existing_boundary_note']})"
        if matched_wish:
            rec_reason = f"🎯 契合云端协同关注意向「{matched_wish}」，并通过空白能力门禁的高分软件候选"

        res_dict = _verdict(True, "Rule 8 (空白能力候选通过)", rec_reason, score=score)
        if d_plans := deal.get("plans"):
            res_dict["deal"]["plans"] = d_plans
        return res_dict

    def audit_deal(self, deal: Dict[str, Any]) -> Tuple[bool, str, float]:
        res = self.audit_deal_steps(deal)
        return res["should_recommend"], res["reason"], res["score"]


def resolve_binary() -> str:
    """Finds appsumo binary in local repo or PATH."""
    repo_bin = Path(__file__).resolve().parent.parent / "appsumo"
    if repo_bin.is_file() and os.access(repo_bin, os.X_OK):
        return str(repo_bin)
    which_bin = shutil.which("appsumo")
    if which_bin:
        return which_bin
    return str(repo_bin)


def clean_product_slug(deal_input: str) -> str:
    """Extracts clean product slug from URL or bare slug."""
    raw = str(deal_input).strip()
    raw = raw.split("#")[0].split("?")[0].strip()
    if raw.startswith("http://") or raw.startswith("https://"):
        try:
            from urllib.parse import urlparse
            p = urlparse(raw).path.strip("/")
            parts = [seg for seg in p.split("/") if seg]
            for i, part in enumerate(parts):
                if part == "products" and i + 1 < len(parts) and parts[i + 1]:
                    return parts[i + 1]
            if parts:
                return parts[-1]
        except Exception:
            pass
    if "products/" in raw:
        parts = [seg for seg in raw.split("/") if seg]
        for i, part in enumerate(parts):
            if part == "products" and i + 1 < len(parts) and parts[i + 1]:
                return parts[i + 1]
    parts = [seg for seg in raw.split("/") if seg]
    if parts:
        return parts[-1]
    return raw


def _normalize_scraped_deal(d: Dict[str, Any], slug: str) -> Dict[str, Any]:
    """Normalizes deal representations from SQLite, scraped JSON, or wire API into a standard Deal dict."""
    plans = d.get("plans") or []
    first_plan = plans[0] if (isinstance(plans, list) and plans) else {}
    ratings = d.get("ratings") or {}
    deal_review = d.get("deal_review") or {}
    attrs = d.get("attributes") or {}
    tax = d.get("taxonomy") or {}

    raw_price = first_plan.get("price") if isinstance(first_plan, dict) else None
    if raw_price is None:
        raw_price = d.get("price")
    raw_orig = first_plan.get("original_price") if isinstance(first_plan, dict) else None
    if raw_orig is None:
        raw_orig = d.get("original_price")

    raw_rating = None
    if isinstance(ratings, dict) and ratings.get("average_rating") is not None:
        raw_rating = ratings["average_rating"]
    elif isinstance(deal_review, dict) and deal_review.get("average_rating") is not None:
        raw_rating = deal_review["average_rating"]
    elif d.get("average_rating") is not None:
        raw_rating = d["average_rating"]

    raw_reviews = None
    if isinstance(ratings, dict) and ratings.get("review_count") is not None:
        raw_reviews = ratings["review_count"]
    elif isinstance(deal_review, dict) and deal_review.get("review_count") is not None:
        raw_reviews = deal_review["review_count"]
    elif d.get("review_count") is not None:
        raw_reviews = d["review_count"]

    alt_to = d.get("alternative_to") or []
    if not alt_to and isinstance(attrs, dict) and attrs.get("alternative_to"):
        alt_to = attrs["alternative_to"]
    if isinstance(alt_to, str):
        try:
            alt_to = json.loads(alt_to)
        except Exception:
            alt_to = [alt_to]

    best_for = d.get("best_for") or []
    if not best_for and isinstance(attrs, dict) and attrs.get("best_for"):
        best_for = attrs["best_for"]
    if isinstance(best_for, str):
        try:
            best_for = json.loads(best_for)
        except Exception:
            best_for = [best_for]

    integrations = d.get("integrations") or []
    if not integrations and isinstance(attrs, dict) and attrs.get("integrations"):
        integrations = attrs["integrations"]
    if isinstance(integrations, str):
        try:
            integrations = json.loads(integrations)
        except Exception:
            integrations = [integrations]

    subcat = d.get("subcategory") or ""
    if not subcat and isinstance(attrs, dict) and attrs.get("subcategory"):
        s_val = attrs["subcategory"]
        subcat = s_val[0] if isinstance(s_val, list) and s_val else str(s_val)

    cat = d.get("category") or ""
    if not cat and isinstance(attrs, dict) and attrs.get("category"):
        c_val = attrs["category"]
        cat = c_val[0] if isinstance(c_val, list) and c_val else str(c_val)
    elif not cat and isinstance(tax, dict) and tax.get("category"):
        cat = tax["category"].get("value_enumeration", "")

    return {
        "id": d.get("id"),
        "name": d.get("public_name") or d.get("name") or slug.replace("-", " ").title(),
        "slug": d.get("slug") or slug,
        "url": d.get("get_absolute_url") or d.get("appsumo_url") or d.get("url") or f"/products/{slug}/",
        "price": float(raw_price) if raw_price is not None else 0.0,
        "original_price": float(raw_orig) if raw_orig is not None else 0.0,
        "plus_price": float(d.get("plus_price") or d.get("plus_discount_price") or 0.0),
        "is_free": bool(d.get("is_free")),
        "average_rating": float(raw_rating) if raw_rating is not None else None,
        "review_count": int(raw_reviews) if raw_reviews is not None else None,
        "card_description": d.get("card_description") or "",
        "value_prop": d.get("value_prop") or "",
        "subcategory": subcat,
        "category": cat,
        "alternative_to": alt_to,
        "best_for": best_for,
        "integrations": integrations,
        "plans": plans,
        "common_features": d.get("common_features") or [],
        "default_plan_terms": d.get("default_plan_terms") or [],
    }


def _merge_deal_sources(primary: Dict[str, Any], secondary: Dict[str, Any]) -> Dict[str, Any]:
    """Merges two normalized deal dicts, taking higher review_count and preserving rich plans/taxonomy."""
    merged = dict(primary)
    for k, v in secondary.items():
        if v is None or v == "" or v == [] or v == {}:
            continue
        if k == "review_count":
            merged[k] = max(int(merged.get(k) or 0), int(v or 0))
        elif k == "average_rating" and merged.get(k) is None:
            merged[k] = v
        elif not merged.get(k):
            merged[k] = v
    return merged


def fetch_deal_by_slug(slug_or_url: str, bin_path: Optional[str] = None) -> Optional[Dict[str, Any]]:
    """Resolves deal metadata by slug from local SQLite, data files, CLI query, or live API."""
    slug = clean_product_slug(slug_or_url)
    repo_root = Path(__file__).resolve().parent.parent
    resolved: Optional[Dict[str, Any]] = None

    # 1. Query local SQLite database (authoritative catalog snapshot)
    db_candidates = [
        Path.home() / "Library/Application Support/appsumo-cli/appsumo.db",
        Path.home() / ".config/appsumo-cli/appsumo.db",
    ]
    if os.getenv("APPSUMO_DB"):
        db_candidates.insert(0, Path(os.getenv("APPSUMO_DB")))

    for db_path in db_candidates:
        if db_path.exists():
            try:
                import sqlite3
                conn = sqlite3.connect(db_path)
                conn.row_factory = sqlite3.Row
                cursor = conn.cursor()
                cursor.execute(
                    "select * from deals where slug = ? or lower(slug) = lower(?) limit 1",
                    (slug, slug),
                )
                row = cursor.fetchone()
                if row:
                    resolved = _normalize_scraped_deal(dict(row), slug)
                    break
            except Exception:
                pass

    # 2. Local scraped data folder (data/<slug>/deal.json) — merge for fresh review counts & full tier plans
    deal_json_path = repo_root / "data" / slug / "deal.json"
    if deal_json_path.exists():
        try:
            data = json.loads(deal_json_path.read_text(encoding="utf-8"))
            if data:
                scraped_norm = _normalize_scraped_deal(data, slug)
                resolved = _merge_deal_sources(resolved, scraped_norm) if resolved else scraped_norm
        except Exception:
            pass

    if resolved:
        return resolved

    # 3. Query via appsumo deals list --query <slug>
    bin_path = bin_path or resolve_binary()
    cmd = [bin_path, "deals", "list", "--query", slug, "--limit", "10", "--json"]
    try:
        proc = subprocess.run(cmd, capture_output=True, text=True, check=True)
        data = json.loads(proc.stdout)
        deals = data.get("deals", [])
        norm_slug = re.sub(r"[^a-z0-9]", "", slug.lower())
        for d in deals:
            d_slug = d.get("slug") or ""
            if d_slug.lower() == slug.lower() or re.sub(r"[^a-z0-9]", "", d_slug.lower()) == norm_slug:
                return _normalize_scraped_deal(d, slug)
    except Exception:
        pass

    # 4. Direct fetch from AppSumo public browse endpoint via curl
    try:
        api_url = f"https://appsumo.com/api/v2/deals/esbrowse/?query={slug}&per_page=10&sort=newest"
        proc = subprocess.run(
            ["curl", "-s", "-H", "User-Agent: appsumo-cli/buy-advisor", api_url],
            capture_output=True,
            text=True,
            timeout=10,
        )
        if proc.returncode == 0 and proc.stdout:
            data = json.loads(proc.stdout)
            norm_slug = re.sub(r"[^a-z0-9]", "", slug.lower())
            for raw_deal in data.get("deals", []):
                rd_slug = raw_deal.get("slug") or ""
                if rd_slug.lower() == slug.lower() or re.sub(r"[^a-z0-9]", "", rd_slug.lower()) == norm_slug:
                    return _normalize_scraped_deal(raw_deal, slug)
    except Exception:
        pass

    return None


def explain_deal(
    slug_or_url: str,
    assets_file: Path = DEFAULT_ASSETS_MD,
    json_output: bool = False,
    bin_path: Optional[str] = None,
) -> Dict[str, Any]:
    """Diagnostic-First inspector: evaluates a deal and prints or returns detailed trace."""
    kb = AssetKnowledgeBase(assets_file)
    evaluated_skips = (
        load_evaluated_skip_decisions(DEFAULT_PURCHASES_MD)
        if Path(assets_file).resolve() == Path(DEFAULT_ASSETS_MD).resolve()
        else {}
    )
    auditor = DealAuditor(kb, evaluated_skips=evaluated_skips)
    slug = clean_product_slug(slug_or_url)

    deal = fetch_deal_by_slug(slug, bin_path=bin_path)
    if not deal:
        # Fallback minimal payload marked as unresolved so inspector still audits ownership/rules
        deal = {
            "name": slug.replace("-", " ").title(),
            "slug": slug,
            "url": f"/products/{slug}/",
            "price": None,
            "average_rating": None,
            "review_count": None,
            "card_description": f"Deal with slug '{slug}' (unresolved from remote/local catalog)",
            "is_unresolved": True,
        }

    audit_result = auditor.audit_deal_steps(deal)

    if json_output:
        print(json.dumps(audit_result, indent=2, ensure_ascii=False))
        return audit_result

    # Format human-readable Chinese terminal diagnosis
    d = audit_result["deal"]
    price_val = f"${d.get('price', 0):.2f}" if d.get('price') is not None else "未知"
    orig_val = f"${d.get('original_price', 0):.2f}" if d.get('original_price') is not None else "未知"
    rating_val = f"{d.get('rating', 0):.2f}⭐️" if d.get('rating') is not None else "无评分"
    reviews_val = f"{d.get('reviews', 0)} 条评价" if d.get('reviews') is not None else "无评价"

    lines = [
        "=" * 70,
        "🔍 AppSumo 采购决策对账诊断器 (Deal Decision Inspector)",
        "=" * 70,
        "📦 标的信息 (Deal Profile):",
        f"  - 产品名称: {d.get('name')}",
        f"  - 唯一标识: {d.get('slug')} (Canonical ID: {d.get('canonical_id')})",
        f"  - 官方链接: {d.get('url')}",
        f"  - 类目架构: {d.get('category') or '未标明'} / {d.get('subcategory') or '未标明'}",
        f"  - 价格评级: {price_val} (原价 {orig_val}), {rating_val} ({reviews_val})",
        f"  - 宣称替代: {', '.join(d.get('alternative_to') or []) or '无'}",
        f"  - 产品简述: {d.get('card_description', '')[:100]}...",
        "",
        "📋 规则逐项对账链条 (Step-by-Step Rule Audit):",
    ]

    for s in audit_result.get("steps", []):
        icon = "✅ [PASS]" if s["status"] == "PASS" else "🚨 [HIT ]" if s["status"] == "HIT" else "⏭️ [SKIP]"
        lines.append(f"  {icon} Rule {s['step']}: {s['rule_name']} -> {s['detail']}")

    lines.extend([
        "",
        "=" * 70,
        f"🎯 最终裁定: {'✅ RECOMMENDED (发现真实空白机会)' if audit_result['should_recommend'] else '❌ REJECTED (坚决拦截重复轮子)'}",
        f"🚨 触发规则: {audit_result.get('triggered_rule')}",
        f"💡 决策原因: {audit_result.get('reason')}",
    ])
    if audit_result.get("replacement"):
        lines.append(f"🛡️ 既有资产替代: {audit_result['replacement']}")

    plans = d.get("plans") or []
    if plans and isinstance(plans, list):
        lines.extend(["", "📊 套餐层级矩阵与选型对账 (License Tiers & Plan Matrix):"])
        for p in plans:
            if not isinstance(p, dict):
                continue
            tier_num = p.get("tier")
            p_price = p.get("price")
            p_orig = p.get("original_price")
            feats = []
            for pf in p.get("plan_features") or []:
                f_str = pf.get("feature") if isinstance(pf, dict) else str(pf)
                if f_str and f_str.strip():
                    clean_f = re.sub(r"<[^>]+>", "", f_str).strip()
                    feats.append(clean_f)
            lines.append(f"  • Tier {tier_num}: ${p_price} (原价 ${p_orig}) -> {' | '.join(feats[:6])}")

    lines.append("=" * 70)

    print("\n".join(lines))
    return audit_result


def enrich_deals_with_raw_metadata(deals: List[Dict[str, Any]]) -> List[Dict[str, Any]]:
    """Enriches candidate deals with full attributes, alternative_to, and taxonomy from SQLite raw_json."""
    if not deals:
        return deals
    db_candidates = [
        Path.home() / "Library/Application Support/appsumo-cli/appsumo.db",
        Path.home() / ".config/appsumo-cli/appsumo.db",
    ]
    if os.getenv("APPSUMO_DB"):
        db_candidates.insert(0, Path(os.getenv("APPSUMO_DB")))

    conn = None
    for db_path in db_candidates:
        if db_path.exists():
            try:
                import sqlite3
                conn = sqlite3.connect(db_path)
                conn.row_factory = sqlite3.Row
                break
            except Exception:
                pass
    if not conn:
        return deals

    try:
        cursor = conn.cursor()
        enriched = []
        for d in deals:
            slug = d.get("slug") or ""
            cursor.execute("SELECT raw_json FROM deals WHERE slug=? LIMIT 1", (slug,))
            row = cursor.fetchone()
            if row and row["raw_json"]:
                try:
                    raw_data = json.loads(row["raw_json"])
                    norm = _normalize_scraped_deal(raw_data, slug)
                    for k, v in norm.items():
                        if v and not d.get(k):
                            d[k] = v
                        elif k in ("alternative_to", "subcategory", "category", "card_description", "best_for", "integrations") and v:
                            d[k] = v
                except Exception:
                    pass
            enriched.append(d)
        return enriched
    except Exception:
        return deals
    finally:
        try:
            conn.close()
        except Exception:
            pass


def filter_deals_to_latest_snapshot(
    deals: List[Dict[str, Any]],
    db_path: Optional[Path] = None,
    min_snapshot_size: int = 100,
) -> Tuple[List[Dict[str, Any]], Dict[str, Any]]:
    """Filters local SQLite deal rows down to the latest full catalog snapshot to drop ended deals.

    Only applies when the DB has a latest snapshot_at batch containing at least `min_snapshot_size`
    rows (so single-slug upserts never hide the catalog), and keeps any slug absent from the DB so
    mocked unit tests stay isolated.
    """
    meta: Dict[str, Any] = {"stale_filtered_count": 0, "snapshot_at": None}
    if not deals:
        return deals, meta

    candidates = [db_path] if db_path else [
        Path.home() / "Library/Application Support/appsumo-cli/appsumo.db",
        Path.home() / ".config/appsumo-cli/appsumo.db",
    ]
    if not db_path and os.getenv("APPSUMO_DB"):
        candidates.insert(0, Path(os.getenv("APPSUMO_DB")))

    chosen_db = next((p for p in candidates if p and p.exists()), None)
    if not chosen_db:
        return deals, meta

    import sqlite3
    conn = None
    try:
        conn = sqlite3.connect(chosen_db)
        cur = conn.cursor()
        cur.execute(
            "SELECT snapshot_at, count(*) FROM deals GROUP BY snapshot_at ORDER BY snapshot_at DESC LIMIT 1"
        )
        top = cur.fetchone()
        if not top or not top[0] or int(top[1]) < min_snapshot_size:
            return deals, meta
        latest_ts = str(top[0])
        meta["snapshot_at"] = latest_ts

        cur.execute("SELECT slug, snapshot_at FROM deals")
        slug_ts = {str(r[0]): str(r[1]) for r in cur.fetchall() if r[0] is not None}

        kept: List[Dict[str, Any]] = []
        dropped = 0
        for d in deals:
            slug = str(d.get("slug") or "")
            seen_ts = slug_ts.get(slug)
            if seen_ts is not None and seen_ts < latest_ts:
                dropped += 1
                continue
            kept.append(d)
        meta["stale_filtered_count"] = dropped
        return kept, meta
    except Exception:
        return deals, meta
    finally:
        if conn is not None:
            try:
                conn.close()
            except Exception:
                pass


def fetch_candidate_deals(
    bin_path: str,
    limit: int = 0,
    scan_mode: str = "all_catalog",
    prefer_local: bool = True,
) -> Tuple[List[Dict[str, Any]], Dict[str, Any]]:
    """
    Fetches deals from AppSumo catalog with full pagination tracking.
    Prefers fast local SQLite snapshot when `prefer_local=True` (filtered to the latest full
    snapshot so ended deals are dropped), with automatic live API fallback.

    Args:
        bin_path: path to appsumo binary
        limit: max deals to fetch (0 = all deals across all pages, no cap)
        scan_mode: "all_catalog" (all public deals) or "ideal" (rating >= 4.5, reviews >= 10)
        prefer_local: if True, query local SQLite first (filtered to latest full snapshot)

    Returns:
        (deals_list, fetch_info_dict)
    """
    # 1. Attempt fast local SQLite query first if preferred
    if prefer_local:
        if scan_mode == "ideal":
            local_cmd = [
                bin_path,
                "deals",
                "ideal",
                "--local",
                "--min-rating",
                "4.5",
                "--min-reviews",
                "10",
                "--limit",
                str(limit),
                "--json",
            ]
        else:
            local_cmd = [
                bin_path,
                "deals",
                "list",
                "--local",
                "--limit",
                str(limit),
                "--json",
            ]
        try:
            proc = subprocess.run(local_cmd, capture_output=True, text=True, check=True)
            data = json.loads(proc.stdout)
            deals = data.get("deals", [])
            if deals:
                deals, snap_meta = filter_deals_to_latest_snapshot(deals)
                fetch_info = data.get("fetch", {})
                fetch_info["warnings"] = data.get("warnings", [])
                fetch_info["source"] = "local_sqlite"
                fetch_info["stale_filtered_count"] = snap_meta.get("stale_filtered_count", 0)
                if snap_meta.get("snapshot_at"):
                    fetch_info["snapshot_at"] = snap_meta["snapshot_at"]
                if snap_meta.get("stale_filtered_count"):
                    fetch_info["declared_total"] = len(deals)
                    fetch_info["scanned_deals"] = len(deals)
                    fetch_info["unique_deals"] = len(deals)
                deals = enrich_deals_with_raw_metadata(deals)
                return deals, fetch_info
        except Exception:
            pass

    # 2. Live remote catalog query (fallback or explicit live mode)
    if scan_mode == "ideal":
        cmd = [
            bin_path,
            "deals",
            "ideal",
            "--min-rating",
            "4.5",
            "--min-reviews",
            "10",
            "--limit",
            str(limit),
            "--json",
        ]
    else:
        cmd = [
            bin_path,
            "deals",
            "list",
            "--limit",
            str(limit),
            "--json",
        ]

    try:
        proc = subprocess.run(cmd, capture_output=True, text=True, check=True)
        data = json.loads(proc.stdout)
        deals = data.get("deals", [])
        fetch_info = data.get("fetch", {})
        fetch_info["warnings"] = data.get("warnings", [])
        fetch_info["source"] = "live_api"
        deals = enrich_deals_with_raw_metadata(deals)
        return deals, fetch_info
    except Exception as e:
        print(f"Error fetching deals via CLI ({cmd}): {e}", file=sys.stderr)
        return [], {"error": str(e), "complete": False, "unique_deals": 0}


def _get_notion_opener() -> Any:
    """Returns an OpenerDirector with local proxy configured if available, falling back cleanly."""
    import urllib.request
    proxy_url = os.environ.get("https_proxy") or os.environ.get("HTTPS_PROXY") or os.environ.get("http_proxy") or os.environ.get("HTTP_PROXY")
    if not proxy_url:
        import socket
        for port in (7897, 7890):
            try:
                with socket.socket(socket.AF_INET, socket.SOCK_STREAM) as s:
                    s.settimeout(0.2)
                    if s.connect_ex(("127.0.0.1", port)) == 0:
                        proxy_url = f"http://127.0.0.1:{port}"
                        break
            except Exception:
                pass
    if proxy_url:
        return urllib.request.build_opener(urllib.request.ProxyHandler({"http": proxy_url, "https": proxy_url}))
    return urllib.request.build_opener()


def _execute_notion_request(req: Any, timeout: int = 15, max_retries: int = 3) -> Optional[bytes]:
    """Executes a Notion API request with adaptive retry, exponential backoff, and proxy fallback."""
    import time
    opener = _get_notion_opener()
    last_err = None
    for attempt in range(1, max_retries + 1):
        try:
            with opener.open(req, timeout=timeout) as resp:
                if resp.status in (200, 201, 204):
                    return resp.read()
                return resp.read()
        except Exception as e:
            last_err = e
            if attempt < max_retries:
                time.sleep(1.0 * attempt)
    print(f"Notice: Notion request failed after {max_retries} attempts: {last_err}", file=sys.stderr)
    return None


def extract_notion_block_text(block: Dict[str, Any]) -> str:
    """Extracts plain text content from a Notion block across all text-bearing types."""
    btype = block.get("type", "")
    if btype and btype in block and isinstance(block[btype], dict):
        rt = block[btype].get("rich_text", [])
        if isinstance(rt, list):
            return "".join(t.get("plain_text", "") for t in rt if isinstance(t, dict)).strip()
    return ""


def fetch_cloud_doc_directives(page_id: str, token: str) -> Dict[str, Any]:
    """
    Reads human directives, wishlist, blacklist, and feedback from Notion co-maintained doc.
    Preserves and respects user manual inputs.
    """
    directives: Dict[str, Any] = {
        "wishlist": [],
        "blacklist": [],
        "new_assets": [],
        "feedback": [],
        "raw_directives_found": False,
        "has_human_zone": False,
    }
    if not token or not page_id:
        return directives

    import urllib.request

    headers = {
        "Authorization": f"Bearer {token}",
        "Notion-Version": "2022-06-28",
    }
    url = f"https://api.notion.com/v1/blocks/{page_id}/children?page_size=100"
    try:
        req = urllib.request.Request(url, headers=headers)
        resp_bytes = _execute_notion_request(req, timeout=15)
        if not resp_bytes:
            return directives

        data = json.loads(resp_bytes.decode("utf-8"))
        blocks = data.get("results", [])

        def _process_children(parent_id: str, target_key: str):
            c_url = f"https://api.notion.com/v1/blocks/{parent_id}/children?page_size=50"
            c_req = urllib.request.Request(c_url, headers=headers)
            c_resp = _execute_notion_request(c_req, timeout=10)
            if not c_resp:
                return
            c_data = json.loads(c_resp.decode("utf-8"))
            for item in c_data.get("results", []):
                itxt = extract_notion_block_text(item)
                if not itxt:
                    continue
                clean = re.sub(r"^[\s•\-\*]+", "", itxt).strip()
                if (
                    clean.startswith("（在此")
                    or clean.startswith("(在此")
                    or clean.startswith("（示例")
                    or clean.startswith("(示例")
                ):
                    continue
                if clean:
                    directives[target_key].append(clean)
                    directives["raw_directives_found"] = True

        for block in blocks:
            txt = extract_notion_block_text(block)
            if "【人工采购意向与协同反馈区" in txt or "Human Directives & Feedback" in txt:
                directives["has_human_zone"] = True

            target_key = None
            if "【当前关注领域与愿望清单" in txt or "Wishlist" in txt:
                target_key = "wishlist"
            elif "【黑名单与绝对不买禁令" in txt or "Blacklist" in txt:
                target_key = "blacklist"
            elif "【近期新购/外部资产录入" in txt or "Newly Acquired" in txt:
                target_key = "new_assets"
            elif "【对往期推荐的反馈与批注" in txt or "Feedback on Prior Runs" in txt:
                target_key = "feedback"

            if target_key:
                directives["has_human_zone"] = True
                if block.get("has_children"):
                    _process_children(block.get("id"), target_key)

    except Exception as e:
        print(f"Notice: fetch cloud doc directives encountered non-fatal error: {e}", file=sys.stderr)

    return directives


def build_human_directives_blocks() -> List[Dict[str, Any]]:
    """Builds the canonical Zone 1 Human Directives & Feedback blocks."""
    return [
        {
            "object": "block",
            "type": "callout",
            "callout": {
                "icon": {"type": "emoji", "emoji": "👤"},
                "rich_text": [
                    {
                        "type": "text",
                        "text": {"content": "【人工采购意向与协同反馈区 / Human Directives & Feedback】\n"},
                        "annotations": {"bold": True, "color": "blue"},
                    },
                    {
                        "type": "text",
                        "text": {
                            "content": (
                                "协同机制：Vec 在此输入关注领域、黑名单禁令或新购资产。"
                                "每周一早 09:00 Agent 自动读取作为最高优先级输入对账，绝不覆盖您编辑的内容。"
                            )
                        },
                    },
                ],
            },
        },
        {
            "object": "block",
            "type": "toggle",
            "toggle": {
                "rich_text": [
                    {"type": "text", "text": {"content": "🎯 【当前关注领域与愿望清单 (Wishlist)】"}, "annotations": {"bold": True}}
                ],
                "children": [
                    {
                        "object": "block",
                        "type": "bulleted_list_item",
                        "bulleted_list_item": {
                            "rich_text": [
                                {
                                    "type": "text",
                                    "text": {
                                        "content": "（在此填写您希望寻找的工具类型/场景，例如：海外短剧/视频AI剪辑与本地化、SEO反向链接收录监控等）"
                                    },
                                }
                            ]
                        },
                    }
                ],
            },
        },
        {
            "object": "block",
            "type": "toggle",
            "toggle": {
                "rich_text": [
                    {"type": "text", "text": {"content": "🛑 【黑名单与绝对不买禁令 (Blacklist & Vetoes)】"}, "annotations": {"bold": True}}
                ],
                "children": [
                    {
                        "object": "block",
                        "type": "bulleted_list_item",
                        "bulleted_list_item": {
                            "rich_text": [
                                {
                                    "type": "text",
                                    "text": {
                                        "content": "（在此填写坚决不买或已有替代品的品类，例如：普通客服聊天插件/CRM、Canva模板包与商业教程等）"
                                    },
                                }
                            ]
                        },
                    }
                ],
            },
        },
        {
            "object": "block",
            "type": "toggle",
            "toggle": {
                "rich_text": [
                    {"type": "text", "text": {"content": "🛒 【近期新购/外部资产录入 (Newly Acquired Assets)】"}, "annotations": {"bold": True}}
                ],
                "children": [
                    {
                        "object": "block",
                        "type": "bulleted_list_item",
                        "bulleted_list_item": {
                            "rich_text": [
                                {
                                    "type": "text",
                                    "text": {
                                        "content": "（在此登记人工新购入或外部获得的软件资产，Agent 读取后直接加入防重底座并同步本地）"
                                    },
                                }
                            ]
                        },
                    }
                ],
            },
        },
        {
            "object": "block",
            "type": "toggle",
            "toggle": {
                "rich_text": [
                    {"type": "text", "text": {"content": "💬 【对往期推荐的反馈与批注 (User Feedback on Prior Runs)】"}, "annotations": {"bold": True}}
                ],
                "children": [
                    {
                        "object": "block",
                        "type": "bulleted_list_item",
                        "bulleted_list_item": {
                            "rich_text": [
                                {
                                    "type": "text",
                                    "text": {
                                        "content": "（在此对往期推荐填写决策意见，例如：“WP Reset: 暂不考虑”、“Memogram: 已购入/不匹配”）"
                                    },
                                }
                            ]
                        },
                    }
                ],
            },
        },
        {"object": "block", "type": "divider", "divider": {}},
    ]


def sync_co_maintained_notion_doc(
    page_id: str,
    title: str,
    new_agent_blocks: List[Dict[str, Any]],
    directives: Optional[Dict[str, Any]] = None,
    token: Optional[str] = None,
) -> bool:
    """
    Safely co-maintains the cloud Notion document without erasing human manual inputs.
    - Preserves block 0 (original task/prompt).
    - Preserves Zone 1 (Human Directives & Feedback). Creates it if absent.
    - Archives prior agent run summaries into Zone 3 (Historical Archive).
    - Replaces only Zone 2 (Agent Automated Run Verdict).
    - Updates page title and status property atomically.
    """
    env_path = Path.home() / ".gemini/antigravity/skills/notion-mcp-connector/.env"
    token = token or os.getenv("NOTION_TOKEN") or os.getenv("NOTION_API_KEY")
    if not token and env_path.exists():
        for line in env_path.read_text().splitlines():
            if line.startswith("NOTION_TOKEN=") or line.startswith("NOTION_API_KEY="):
                token = line.split("=", 1)[1].strip().strip("\"'")
                break

    if not token:
        print("Warning: Notion token not found; skipping Notion live push.", file=sys.stderr)
        return False

    import urllib.request

    headers = {
        "Authorization": f"Bearer {token}",
        "Notion-Version": "2022-06-28",
        "Content-Type": "application/json",
    }

    # 1. Fetch current blocks
    get_url = f"https://api.notion.com/v1/blocks/{page_id}/children?page_size=100"
    append_url = f"https://api.notion.com/v1/blocks/{page_id}/children"
    req = urllib.request.Request(get_url, headers=headers)
    resp_bytes = _execute_notion_request(req, timeout=15)
    if not resp_bytes:
        return False

    data = json.loads(resp_bytes.decode("utf-8"))
    existing_blocks = data.get("results", [])

    has_human_zone = False
    archive_block_id = None
    agent_block_ids: List[str] = []
    prior_summary_items: List[str] = []
    prior_date_str = ""

    for idx, block in enumerate(existing_blocks):
        txt = extract_notion_block_text(block)
        bid = block.get("id")
        btype = block.get("type", "")

        # Always preserve block 0 (original prompt)
        if idx == 0:
            if (
                "【人工采购意向与协同反馈区" in txt
                or "Human Directives & Feedback" in txt
                or "【当前关注领域与愿望清单" in txt
                or "【黑名单与绝对不买禁令" in txt
                or "【近期新购/外部资产录入" in txt
                or "【对往期推荐的反馈与批注" in txt
            ):
                has_human_zone = True
            continue

        # Human Zone Detection
        if (
            "【人工采购意向与协同反馈区" in txt
            or "Human Directives & Feedback" in txt
            or "【当前关注领域与愿望清单" in txt
            or "【黑名单与绝对不买禁令" in txt
            or "【近期新购/外部资产录入" in txt
            or "【对往期推荐的反馈与批注" in txt
        ):
            has_human_zone = True
            continue

        # Divider between zones
        if btype == "divider" and has_human_zone and not agent_block_ids:
            continue

        # Archive Block Detection
        if "【往期对账与决策留痕" in txt or "Historical Archive" in txt:
            archive_block_id = bid
            continue

        # Agent blocks detection
        if (
            "🎯 AppSumo 每周全量资产对账与推荐巡检" in txt
            or "全量分页对账巡检" in txt
            or "云端协同指令已生效" in txt
            or ("发现" in txt and "款真正填补空白能力的推荐软件" in txt)
            or "核心结论：当前全量目录暂无必须购买的 Deal" in txt
            or "🔍 查看详细过滤日志" in txt
            or "🤖 AppSumo AI Pool Verdict" in txt
            or txt.startswith("• ")
        ):
            agent_block_ids.append(bid)
            if "🎯 AppSumo 每周全量资产对账与推荐巡检" in txt:
                m = re.search(r"\((\d{4}-\d{2}-\d{2}[^\)]*)\)", txt)
                if m:
                    prior_date_str = m.group(1).split()[0]
            elif "🤖 AppSumo AI Pool Verdict" in txt:
                m = re.search(r"\((\d{4}-\d{2}-\d{2}[^\)]*)\)", txt)
                if m:
                    prior_date_str = m.group(1).split()[0]
            elif txt.startswith("• ") and ("($" in txt or "⭐️" in txt or prior_date_str):
                prior_summary_items.append(txt.split(":", 1)[0].replace("• ", "").strip())

    # Build prior archive entry if we detected older recommendations
    archive_entry_text = None
    if prior_date_str:
        if prior_summary_items:
            archive_entry_text = f"• {prior_date_str}: 推荐 {len(prior_summary_items)} 款 ({', '.join(prior_summary_items)})"
        else:
            archive_entry_text = f"• {prior_date_str}: 全量对账无重叠缺口，0 采购建议"

    # 2. If Human Zone does not exist, initialize it right now
    if not has_human_zone:
        init_payload = {"children": build_human_directives_blocks()}
        append_req = urllib.request.Request(append_url, data=json.dumps(init_payload).encode("utf-8"), headers=headers, method="PATCH")
        _execute_notion_request(append_req, timeout=15)

    # 3. Delete ONLY prior agent blocks (Strictly preserving human and archive blocks)
    for bid in agent_block_ids:
        del_url = f"https://api.notion.com/v1/blocks/{bid}"
        del_req = urllib.request.Request(del_url, headers=headers, method="DELETE")
        _execute_notion_request(del_req, timeout=10, max_retries=2)

    # 4. Append new agent verdict blocks
    verdict_payload = {"children": new_agent_blocks}
    append_verdict_req = urllib.request.Request(append_url, data=json.dumps(verdict_payload).encode("utf-8"), headers=headers, method="PATCH")
    append_resp = _execute_notion_request(append_verdict_req, timeout=15, max_retries=3)
    append_ok = append_resp is not None

    # 5. Handle Archive Block
    if archive_entry_text:
        if archive_block_id:
            arch_url = f"https://api.notion.com/v1/blocks/{archive_block_id}/children"
            arch_payload = {
                "children": [
                    {
                        "object": "block",
                        "type": "bulleted_list_item",
                        "bulleted_list_item": {"rich_text": [{"type": "text", "text": {"content": archive_entry_text}}]},
                    }
                ]
            }
            arch_req = urllib.request.Request(arch_url, data=json.dumps(arch_payload).encode("utf-8"), headers=headers, method="PATCH")
            _execute_notion_request(arch_req, timeout=10)
        else:
            # Create archive block
            new_arch_payload = {
                "children": [
                    {
                        "object": "block",
                        "type": "toggle",
                        "toggle": {
                            "rich_text": [
                                {"type": "text", "text": {"content": "📜 【往期对账与决策留痕 (Historical Archive)】"}, "annotations": {"bold": True}}
                            ],
                            "children": [
                                {
                                    "object": "block",
                                    "type": "bulleted_list_item",
                                    "bulleted_list_item": {"rich_text": [{"type": "text", "text": {"content": archive_entry_text}}]},
                                }
                            ],
                        },
                    }
                ]
            }
            new_arch_req = urllib.request.Request(append_url, data=json.dumps(new_arch_payload).encode("utf-8"), headers=headers, method="PATCH")
            _execute_notion_request(new_arch_req, timeout=15)

    # 6. Update Page Title and Status
    page_url = f"https://api.notion.com/v1/pages/{page_id}"
    page_payload = {
        "properties": {
            "Name": {
                "title": [
                    {
                        "type": "text",
                        "text": {"content": "⭐️ AppSumo 协同采购决策与资产对账中枢 (AppSumo Buy Advisor Hub)"},
                    }
                ]
            },
            "Status": {"status": {"name": "Done"}},
        }
    }
    page_req = urllib.request.Request(page_url, data=json.dumps(page_payload).encode("utf-8"), headers=headers, method="PATCH")
    _execute_notion_request(page_req, timeout=15, max_retries=3)

    return append_ok


def push_notion_resolution(page_id: str, title: str, blocks: List[Dict[str, Any]], directives: Optional[Dict[str, Any]] = None) -> bool:
    """Backward-compatible wrapper routing to safe cloud co-maintenance."""
    return sync_co_maintained_notion_doc(page_id, title, blocks, directives=directives)


def build_notion_blocks(
    audited_count: int,
    recommended: List[Tuple[Dict[str, Any], str, float]],
    rejections: List[Tuple[Dict[str, Any], str]],
    fetch_info: Optional[Dict[str, Any]] = None,
    directives: Optional[Dict[str, Any]] = None,
    owned_assets_count: Optional[int] = None,
) -> List[Dict[str, Any]]:
    """Builds rich Notion blocks for the cadence run with pagination reconciliation audit."""
    now_str = datetime.datetime.now().strftime("%Y-%m-%d %H:%M:%S")
    fetch_info = fetch_info or {}
    declared = fetch_info.get("declared_total") or audited_count
    complete = fetch_info.get("complete", True)
    requests = fetch_info.get("requests", 1)
    scanned = fetch_info.get("scanned_deals") or declared
    status_str = "全量对账完整 (0 截断)" if complete else "⚠️ 注意：分页存在截断"
    assets_label = f"{owned_assets_count} 款" if owned_assets_count is not None else "已购"

    callout_text = (
        f"全量分页对账巡检：已扫描 AppSumo 目录全部 {scanned} / {declared} 款在售 Deals "
        f"({status_str}，共发起 {requests} 批次请求，来源: {fetch_info.get('source', 'catalog')})，"
        f"结合 {assets_label}已购 SaaS 资产底册及云端人工意向严格防重对账。"
    )

    blocks = [
        {
            "object": "block",
            "type": "heading_2",
            "heading_2": {
                "rich_text": [
                    {
                        "type": "text",
                        "text": {"content": f"🎯 AppSumo 每周全量资产对账与推荐巡检 ({now_str})"},
                    }
                ]
            },
        },
        {
            "object": "block",
            "type": "callout",
            "callout": {
                "icon": {"type": "emoji", "emoji": "🛡️"},
                "rich_text": [
                    {
                        "type": "text",
                        "text": {"content": callout_text},
                    }
                ],
            },
        },
    ]

    if directives and directives.get("raw_directives_found"):
        w_cnt = len(directives.get("wishlist") or [])
        b_cnt = len(directives.get("blacklist") or [])
        a_cnt = len(directives.get("new_assets") or [])
        f_cnt = len(directives.get("feedback") or [])
        blocks.append({
            "object": "block",
            "type": "callout",
            "callout": {
                "icon": {"type": "emoji", "emoji": "📌"},
                "rich_text": [
                    {
                        "type": "text",
                        "text": {
                            "content": (
                                f"云端协同指令已生效：融合人工意向清单 "
                                f"(关注意向: {w_cnt} 条，黑名单禁令: {b_cnt} 条，云端新录入资产: {a_cnt} 条，往期反馈: {f_cnt} 条)"
                            )
                        },
                        "annotations": {"bold": True, "color": "blue"},
                    }
                ],
            },
        })

    if not recommended:
        blocks.append({
            "object": "block",
            "type": "paragraph",
            "paragraph": {
                "rich_text": [
                    {
                        "type": "text",
                        "text": {
                            "content": (
                                "✅ 核心结论：当前全量目录暂无必须购买的 Deal。所有候选产品均与现有轮子"
                                "（如 Albato, Zernio, Taku, TrustMate, Encharge, Zylvie, SleekBio, GoBrunch, BetterLinks, FlipBooklets 等）功能重叠，"
                                "坚决不推销重复轮子（0 采购推荐，保护注意力与资金）。"
                            )
                        },
                        "annotations": {"bold": True, "color": "green"},
                    }
                ]
            },
        })
    else:
        blocks.append({
            "object": "block",
            "type": "heading_3",
            "heading_3": {
                "rich_text": [
                    {
                        "type": "text",
                        "text": {"content": f"💡 发现 {len(recommended)} 款真正填补空白能力的推荐软件："},
                    }
                ]
            },
        })
        for deal, reason, score in recommended:
            name = deal.get("name", "")
            price = deal.get("price", 0)
            orig = deal.get("original_price", 0)
            rating = deal.get("average_rating", 0)
            reviews = deal.get("review_count", 0)
            url = f"https://appsumo.com{deal.get('url', '')}"
            desc = deal.get("card_description", "")

            blocks.append({
                "object": "block",
                "type": "paragraph",
                "paragraph": {
                    "rich_text": [
                        {
                            "type": "text",
                            "text": {"content": f"• {name} (${price}, 原价 ${orig}, {rating}⭐️/{reviews}条评价): "},
                            "annotations": {"bold": True},
                        },
                        {"type": "text", "text": {"content": f"{desc}\n  理由: {reason}\n  链接: "}},
                        {"type": "text", "text": {"content": url, "link": {"url": url}}},
                    ]
                },
            })

    # Summary of filtered categories in a toggle block
    blocks.append({
        "object": "block",
        "type": "toggle",
        "toggle": {
            "rich_text": [
                {
                    "type": "text",
                    "text": {"content": f"🔍 查看详细过滤日志 (已拦截全部 {len(rejections)} 款重叠轮子/低质素材)"},
                }
            ],
            "children": [
                {
                    "object": "block",
                    "type": "paragraph",
                    "paragraph": {
                        "rich_text": [
                            {
                                "type": "text",
                                "text": {
                                    "content": "\n".join(
                                        f"• {deal.get('name', '')[:25]}: {reason}"
                                        for deal, reason in rejections[:20]
                                    )
                                },
                            }
                        ]
                    },
                }
            ],
        },
    })

    return blocks


def _send_slack_request(
    url: str,
    payload: dict,
    token: str,
    retries: int = 2,
) -> dict:
    """Internal helper to dispatch Slack API request with proxy awareness and retry backoff."""
    req = urllib.request.Request(
        url,
        data=json.dumps(payload).encode("utf-8"),
        headers={
            "Authorization": f"Bearer {token}",
            "Content-Type": "application/json; charset=utf-8",
        },
    )
    opener = _get_notion_opener()
    for attempt in range(retries + 1):
        try:
            with opener.open(req, timeout=15) as resp:
                data = json.loads(resp.read().decode("utf-8"))
                if not data.get("ok") and data.get("error") == "ratelimited" and attempt < retries:
                    time.sleep(5)
                    continue
                return data
        except urllib.error.HTTPError as err:
            if err.code == 429 and attempt < retries:
                retry_after = 5
                try:
                    retry_after = min(int(err.headers.get("Retry-After", 5)), 30)
                except Exception:
                    pass
                time.sleep(retry_after)
                continue
            try:
                body = err.read().decode("utf-8")
                return {"ok": False, "error": f"http_{err.code}: {body}"}
            except Exception:
                return {"ok": False, "error": f"http_{err.code}"}
        except Exception as e:
            if attempt < retries:
                time.sleep(1.0 * (attempt + 1))
                continue
            return {"ok": False, "error": str(e)}
    return {"ok": False, "error": "max_retries_exceeded"}


def notify_slack_summary(
    result: Dict[str, Any],
    notion_page_id: str,
    channel: Optional[str] = None,
    token: Optional[str] = None,
    existing_ts: Optional[str] = None,
) -> Dict[str, Any]:
    """
    Sends or updates a concise executive digest of the AppSumo Buy Advisor run in Slack.
    Default channel: C091GLVKLJU (#headquarters) or SLACK_CHANNEL env var.
    Uses token from SLACK_BOT_TOKEN, SLACK_TOKEN, or ~/.slack/credentials.json.
    If existing_ts is provided, updates the message via chat.update to prevent spam.
    Returns structured delivery dict:
    {"status": "posted"|"updated"|"failed"|"skipped", "ts": Optional[str], "error": Optional[str]}
    """
    target_channel = channel or os.environ.get("SLACK_CHANNEL", "C091GLVKLJU")
    slack_token = token or os.environ.get("SLACK_BOT_TOKEN") or os.environ.get("SLACK_TOKEN")
    if not slack_token:
        slack_creds_path = Path.home() / ".slack" / "credentials.json"
        if slack_creds_path.exists():
            try:
                creds = json.loads(slack_creds_path.read_text(encoding="utf-8"))
                slack_token = creds.get("T05C2FLHA2J", {}).get("token")
            except Exception:
                pass
    if not slack_token or not target_channel:
        return {"status": "skipped", "ts": None, "error": "missing_token_or_channel"}

    recommended = result.get("recommended", [])
    audited = result.get("audited_count", 0)
    owned = result.get("owned_assets_indexed", 0)
    now_str = datetime.datetime.now(datetime.timezone.utc).strftime("%Y-%m-%d %H:%M UTC")

    blocks = [
        {
            "type": "header",
            "text": {
                "type": "plain_text",
                "text": "⭐️ AppSumo 每周资产对账与采购推荐报告"[:150],
                "emoji": True,
            },
        },
        {
            "type": "section",
            "text": {
                "type": "mrkdwn",
                "text": (
                    f"*巡检时间*: `{now_str}`\n"
                    f"*全量对账*: 审计 *{audited}* 款 Deals · 对比 *{owned}* 款已购资产\n"
                    f"*决策结论*: "
                    + (
                        f"🎯 发现 *{len(recommended)}* 款填补空白能力候选"
                        if recommended
                        else "🛡️ 全量 Deals 与既有轮子重叠，本周建议 *0 采购*"
                    )
                )[:3000],
            },
        },
    ]

    # Block Kit 50 blocks limit protection: display up to 8 recommended deals
    max_deals_in_slack = 8
    if recommended:
        blocks.append({
            "type": "section",
            "text": {"type": "mrkdwn", "text": "*推荐产品清单*:"},
        })
        for r in recommended[:max_deals_in_slack]:
            deal_name = str(r.get("name", "Unknown"))[:80]
            deal_url = r.get("url", "https://appsumo.com")
            price = r.get("price", "—")
            raw_reason = str(r.get("reason", ""))[:250]
            blocks.append({
                "type": "section",
                "text": {
                    "type": "mrkdwn",
                    "text": f"• <{deal_url}|*{deal_name}*> (${price})\n  _{raw_reason}_",
                },
            })
        if len(recommended) > max_deals_in_slack:
            overflow_count = len(recommended) - max_deals_in_slack
            blocks.append({
                "type": "context",
                "elements": [
                    {
                        "type": "mrkdwn",
                        "text": f"ℹ️ 另有 *{overflow_count}* 款推荐候选，已达单条消息展示预算，请直达 Notion 协同决策中枢查看完整清单。",
                    }
                ],
            })

    clean_notion_id = notion_page_id.replace("-", "")
    blocks.append({
        "type": "context",
        "elements": [
            {
                "type": "mrkdwn",
                "text": f"📖 <https://app.notion.com/p/cadence-AppSumo-{clean_notion_id}|打开 Notion 协同决策中枢> · 节律代号: `CAD-20261007-appsumo-weekly-buy-advisor`",
            }
        ],
    })

    method_endpoint = "https://slack.com/api/chat.update" if existing_ts else "https://slack.com/api/chat.postMessage"
    payload = {
        "channel": target_channel,
        "text": f"⭐️ AppSumo 每周采购推荐: 审计 {audited} 款，发现 {len(recommended)} 款推荐候选",
        "blocks": blocks,
    }
    if existing_ts:
        payload["ts"] = existing_ts

    resp_data = _send_slack_request(method_endpoint, payload, slack_token, retries=1)

    if resp_data.get("ok"):
        delivery_ts = resp_data.get("ts") or existing_ts
        if existing_ts:
            # Post a thread reply to alert humans about the update
            thread_payload = {
                "channel": target_channel,
                "thread_ts": existing_ts,
                "text": f"🔄 本周采购推荐已于 `{now_str}` 原地对账刷新，见上方主卡片。",
            }
            _send_slack_request("https://slack.com/api/chat.postMessage", thread_payload, slack_token, retries=0)
            return {"status": "updated", "ts": delivery_ts, "error": None}
        else:
            return {"status": "posted", "ts": delivery_ts, "error": None}

    # If update failed because message was deleted or window closed, fall back to postMessage
    if existing_ts and resp_data.get("error") in (
        "message_not_found",
        "cant_update_message",
        "channel_not_found",
        "edit_window_closed",
    ):
        return notify_slack_summary(
            result,
            notion_page_id=notion_page_id,
            channel=channel,
            token=token,
            existing_ts=None,
        )

    err_msg = resp_data.get("error", "unknown_error")
    print(f"Notice: Slack notification error: {err_msg}", file=sys.stderr)
    return {"status": "failed", "ts": None, "error": err_msg}


def redeliver_notifications(
    state_dir: Path,
    notion_page_id: str = DEFAULT_NOTION_PAGE_ID,
    notify_slack: bool = True,
    channel: Optional[str] = None,
    token: Optional[str] = None,
) -> Dict[str, Any]:
    """Re-delivers Notion and Slack notifications from existing state and receipt without re-auditing."""
    state_file = state_dir / "state.json"
    if not state_file.exists():
        raise FileNotFoundError(f"Cannot redeliver: {state_file} does not exist.")

    state_data = json.loads(state_file.read_text(encoding="utf-8"))
    receipt_path = Path(state_data.get("receipt_path", ""))

    result = {
        "status": state_data.get("last_status", "success"),
        "audited_count": state_data.get("audited_count", 0),
        "owned_assets_indexed": 69,
        "recommended": [],
    }

    if receipt_path.exists():
        content = receipt_path.read_text(encoding="utf-8")
        rec_match = re.search(r"### 推荐产品清单\n([\s\S]*?)(?=\n##|$)", content)
        if rec_match:
            for line in rec_match.group(1).splitlines():
                deal_line = re.search(r"^- \*\*\[(.*?)\]\((.*?)\)\*\* \(\$(.*?),.*?\):\s*(.*)$", line.strip())
                if deal_line:
                    result["recommended"].append({
                        "name": deal_line.group(1),
                        "url": deal_line.group(2),
                        "price": deal_line.group(3),
                        "reason": deal_line.group(4),
                    })

    existing_slack_ts = state_data.get("slack_ts")
    slack_result = {"status": "skipped", "ts": None, "error": None}
    if notify_slack:
        slack_result = notify_slack_summary(
            result,
            notion_page_id=notion_page_id,
            channel=channel,
            token=token,
            existing_ts=existing_slack_ts,
        )

    state_data["slack"] = slack_result
    if slack_result.get("ts"):
        state_data["slack_ts"] = slack_result.get("ts")
    state_data["slack_delivered"] = slack_result.get("status") in ("posted", "updated")
    write_state_atomic(state_file, state_data)

    if notify_slack and slack_result.get("status") == "failed":
        raise DeliveryError(f"Slack redelivery failed: {slack_result.get('error')}")

    week_str = state_data.get("week_key")
    if not week_str:
        today_utc = datetime.datetime.now(datetime.timezone.utc)
        iso_year, iso_week, _ = today_utc.isocalendar()
        week_str = f"{iso_year}-W{iso_week:02d}"
        state_data["week_key"] = week_str

    if week_str:
        marker = state_dir / f"{week_str}.success"
        now_utc = datetime.datetime.now(datetime.timezone.utc).isoformat()
        marker.write_text(f"PASS {now_utc}\n", encoding="utf-8")

    return {
        "status": "redelivered",
        "slack": slack_result,
        "week_key": week_str,
    }


def is_marker_valid_for_iso_week(marker_path: Path, iso_year: int, iso_week: int) -> bool:
    """Return True if marker exists and its embedded PASS timestamp (if any) falls in (iso_year, iso_week)."""
    if not marker_path.exists():
        return False
    try:
        content = marker_path.read_text(encoding="utf-8").strip()
    except Exception:
        return True
    if not content:
        return True
    match = re.match(r"^PASS\s+(\S+)", content)
    if not match:
        return True
    ts_raw = match.group(1)
    if ts_raw.endswith("Z"):
        ts_raw = ts_raw[:-1] + "+00:00"
    try:
        dt = datetime.datetime.fromisoformat(ts_raw)
        if dt.tzinfo is None:
            dt = dt.replace(tzinfo=datetime.timezone.utc)
        else:
            dt = dt.astimezone(datetime.timezone.utc)
        m_year, m_week, _ = dt.isocalendar()
        return (m_year, m_week) == (iso_year, iso_week)
    except ValueError:
        return True


def run_advisor(
    assets_file: Path = DEFAULT_ASSETS_MD,
    notion_page_id: str = DEFAULT_NOTION_PAGE_ID,
    limit: int = 0,
    scan_mode: str = "all_catalog",
    dry_run: bool = False,
    as_json: bool = False,
    force: bool = False,
    notify_slack: bool = True,
) -> Dict[str, Any]:
    """Main entrypoint for running the buy advisor."""
    # 1. State / Skip Check
    state_dir = Path(__file__).resolve().parent.parent / ".run/cadence" / CADENCE_ID
    state_dir.mkdir(parents=True, exist_ok=True)
    state_file = state_dir / "state.json"
    receipts_dir = state_dir / "receipts"
    receipts_dir.mkdir(parents=True, exist_ok=True)

    today_utc = datetime.datetime.now(datetime.timezone.utc)
    today_str = today_utc.date().isoformat()
    iso_year, iso_week, _ = today_utc.isocalendar()
    week_str = f"{iso_year}-W{iso_week:02d}"

    success_marker = state_dir / f"{week_str}.success"

    existing_slack_ts = None
    if state_file.exists():
        try:
            prev_state = json.loads(state_file.read_text(encoding="utf-8"))
            if prev_state.get("week_key") == week_str:
                existing_slack_ts = prev_state.get("slack_ts")
        except Exception as e:
            print(f"Warning: Failed to parse existing state.json: {e}", file=sys.stderr)

    if is_marker_valid_for_iso_week(success_marker, iso_year, iso_week) and not force and not dry_run:
        return {
            "status": "skipped",
            "message": f"本周任务已完成 (Marker: {success_marker.name})，且输入处于静默期，优雅跳过。",
            "recommended": [],
            "audited_count": 0,
            "week_key": week_str,
        }

    # Non-blocking concurrency lock
    lock_file = state_dir / ".run.lock"
    lock_fd = None
    try:
        lock_fd = os.open(lock_file, os.O_CREAT | os.O_RDWR, 0o644)
        fcntl.flock(lock_fd, fcntl.LOCK_EX | fcntl.LOCK_NB)
    except (BlockingIOError, OSError):
        if lock_fd is not None:
            os.close(lock_fd)
        return {
            "status": "locked",
            "message": f"Another instance of {CADENCE_ID} is currently running. Skipping execution.",
            "recommended": [],
            "audited_count": 0,
            "week_key": week_str,
        }

    try:
        # Fetch human directives from cloud doc if notion_page_id provided
        token = None
        directives: Dict[str, Any] = {}
        if notion_page_id:
            env_path = Path.home() / ".gemini/antigravity/skills/notion-mcp-connector/.env"
            token = os.getenv("NOTION_TOKEN") or os.getenv("NOTION_API_KEY")
            if not token and env_path.exists():
                for line in env_path.read_text().splitlines():
                    if line.startswith("NOTION_TOKEN=") or line.startswith("NOTION_API_KEY="):
                        token = line.split("=", 1)[1].strip().strip("\"'")
                        break
            if token:
                directives = fetch_cloud_doc_directives(notion_page_id, token)

        kb = AssetKnowledgeBase(assets_file)
        if directives.get("new_assets"):
            for new_tool in directives["new_assets"]:
                clean_new = str(new_tool).strip()
                if not clean_new:
                    continue
                kb.tools.append({
                    "raw_name": clean_new,
                    "clean_name": clean_new,
                    "status": "active (cloud_doc)",
                    "description": "Cloud Doc Declared",
                })
                kb.tool_names.add(clean_new.lower())
                kb.normalized_names.add(re.sub(r"[^a-z0-9]", "", clean_new.lower()))
        evaluated_skips = (
            load_evaluated_skip_decisions(DEFAULT_PURCHASES_MD)
            if Path(assets_file).resolve() == Path(DEFAULT_ASSETS_MD).resolve()
            else {}
        )
        auditor = DealAuditor(kb, user_directives=directives, evaluated_skips=evaluated_skips)
        bin_path = resolve_binary()

        # 2. Fetch live catalog first so ended deals disappear immediately; fall back to snapshot-filtered SQLite
        deals, fetch_info = fetch_candidate_deals(
            bin_path, limit=limit, scan_mode=scan_mode, prefer_local=False
        )
        if not deals:
            deals, fetch_info = fetch_candidate_deals(
                bin_path, limit=limit, scan_mode=scan_mode, prefer_local=True
            )
        if not deals:
            return {
                "status": "no_data",
                "message": "未能拉取到候选 Deals，可能网络波动或目录暂不可达。",
                "recommended": [],
                "audited_count": 0,
            }

        recommended: List[Tuple[Dict[str, Any], str, float]] = []
        rejections: List[Tuple[Dict[str, Any], str]] = []

        for deal in deals:
            should_rec, reason, score = auditor.audit_deal(deal)
            if should_rec:
                recommended.append((deal, reason, score))
            else:
                rejections.append((deal, reason))

        # Sort recommended by score descending
        recommended.sort(key=lambda x: x[2], reverse=True)

        declared_total = fetch_info.get("declared_total") or len(deals)
        scanned_deals = fetch_info.get("scanned_deals") or declared_total
        pagination_complete = fetch_info.get("complete", True)
        requests_count = fetch_info.get("requests", 1)

        result = {
            "status": "recommended" if recommended else "no_purchase_needed",
            "timestamp": datetime.datetime.now(datetime.timezone.utc).isoformat(),
            "cadence_id": CADENCE_ID,
            "scan_mode": scan_mode,
            "audited_count": len(deals),
            "declared_total": declared_total,
            "scanned_deals": scanned_deals,
            "unique_deals": fetch_info.get("unique_deals", len(deals)),
            "complete_pagination": pagination_complete,
            "requests_count": requests_count,
            "catalog_source": fetch_info.get("source", "unknown"),
            "stale_filtered_count": fetch_info.get("stale_filtered_count", 0),
            "pagination_truncated": fetch_info.get("truncated", False),
            "pagination_warnings": fetch_info.get("warnings", []),
            "owned_assets_indexed": len(kb.tools),
            "rejected_count": len(rejections),
            "recommended_count": len(recommended),
            "cloud_directives_found": directives.get("raw_directives_found", False),
            "recommended": [
                {
                    "name": d.get("name"),
                    "slug": d.get("slug"),
                    "canonical_id": f"appsumo:{d.get('slug')}",
                    "price": d.get("price"),
                    "original_price": d.get("original_price"),
                    "rating": d.get("average_rating"),
                    "review_count": d.get("review_count"),
                    "url": f"https://appsumo.com{d.get('url', '')}",
                    "reason": r,
                    "score": s,
                }
                for d, r, s in recommended
            ],
            "rejection_summary": [
                {"name": d.get("name"), "slug": d.get("slug"), "reason": r}
                for d, r in rejections[:15]
            ],
        }

        # 3. Output receipts & state
        if not dry_run:
            # Write receipt
            receipt_path = receipts_dir / f"{today_str}.md"
            receipt_md = [
                f"# AppSumo Weekly Buy Advisor Receipt - {today_str}",
                "",
                f"- **Cadence ID**: `{CADENCE_ID}`",
                f"- **全量分页对账**: 实际扫描 {scanned_deals} / 官方声明 {declared_total} 款 (审计 {len(deals)} 款, 来源: `{fetch_info.get('source', 'unknown')}`, 完整性: {'✅ 完整零截断' if pagination_complete else '⚠️ 存在截断'}, 请求批次: {requests_count})",
                f"- **Audited Deals**: {len(deals)}",
                f"- **Owned Assets Indexed**: {len(kb.tools)}",
                f"- **Recommended Count**: {len(recommended)}",
                f"- **Cloud Directives Active**: {directives.get('raw_directives_found', False)}",
                f"- **Status**: `{result['status']}`",
                "",
                "## Decision Verdict",
                "",
            ]

            if directives and directives.get("raw_directives_found"):
                receipt_md.append("### 云端协同输入指令 (Cloud Directives)")
                if directives.get("wishlist"):
                    receipt_md.append(f"- **🎯 关注意向 (Wishlist)**: {', '.join(directives['wishlist'])}")
                if directives.get("blacklist"):
                    receipt_md.append(f"- **🛑 黑名单禁令 (Blacklist)**: {', '.join(directives['blacklist'])}")
                if directives.get("new_assets"):
                    receipt_md.append(f"- **🛒 云端录入已拥有资产 (New Assets)**: {', '.join(directives['new_assets'])}")
                if directives.get("feedback"):
                    receipt_md.append(f"- **💬 往期反馈 (Feedback)**: {'; '.join(directives['feedback'])}")
                receipt_md.append("")

            if not recommended:
                receipt_md.append(
                    f"> **✅ 当前无必须采购项**：已全量扫描 AppSumo {len(deals)} 款 Deals，全部与已拥有的 {len(kb.tools)} 款终身软件"
                    "（如 Albato, Zernio, Taku, TrustMate, Encharge, Zylvie, FlipBooklets, SleekBio, GoBrunch 等）重叠或属于低杠杆素材，"
                    "坚决不推销重复轮子（0 采购推荐，保护注意力与资金）。\n"
                )
            else:
                receipt_md.append("### 推荐产品清单\n")
                for item in result["recommended"]:
                    receipt_md.append(
                        f"- **[{item['name']}]({item['url']})** (${item['price']}, 原价 ${item['original_price']}, "
                        f"{item['rating']}⭐️/{item['review_count']}条评价)\n"
                        f"  - **匹配原因**: {item['reason']}\n"
                    )

            receipt_md.append("\n## 被拦截重叠轮子样本 (Top 15)\n")
            for item in result["rejection_summary"]:
                receipt_md.append(f"- **{item['name']}** (`{item['slug']}`): {item['reason']}")

            receipt_path.write_text("\n".join(receipt_md), encoding="utf-8")

            # Push to Notion if page ID provided
            notion_synced = False
            if notion_page_id:
                try:
                    blocks = build_notion_blocks(
                        len(deals),
                        recommended,
                        rejections,
                        fetch_info=fetch_info,
                        directives=directives,
                        owned_assets_count=len(kb.tools),
                    )
                    notion_synced = bool(sync_co_maintained_notion_doc(
                        page_id=notion_page_id,
                        title="⭐️ AppSumo 协同采购决策与资产对账中枢 (AppSumo Buy Advisor Hub)",
                        new_agent_blocks=blocks,
                        directives=directives,
                        token=token,
                    ))
                except Exception as e:
                    print(f"Notice: Notion sync failed: {e}", file=sys.stderr)

            # Notify Slack executive channel (update existing if same week, else post new)
            slack_result = {"status": "skipped", "ts": None, "error": None}
            if notify_slack and not dry_run and notion_page_id:
                slack_result = notify_slack_summary(
                    result,
                    notion_page_id=notion_page_id,
                    existing_ts=existing_slack_ts,
                )

            # Write state.json atomically with ISO 8601 UTC timestamp and delivery receipts
            now_utc_str = datetime.datetime.now(datetime.timezone.utc).isoformat()
            final_slack_ts = slack_result.get("ts") or (existing_slack_ts if slack_result.get("status") != "failed" else None)
            state_data = {
                "cadence_id": CADENCE_ID,
                "week_key": week_str,
                "last_run_at": now_utc_str,
                "last_status": result["status"],
                "audited_count": len(deals),
                "declared_total": declared_total,
                "complete_pagination": pagination_complete,
                "requests_count": requests_count,
                "catalog_source": fetch_info.get("source", "unknown"),
                "stale_filtered_count": fetch_info.get("stale_filtered_count", 0),
                "recommended_count": len(recommended),
                "cloud_directives_found": directives.get("raw_directives_found", False),
                "receipt_path": str(receipt_path),
                "notion_synced": notion_synced,
                "slack": slack_result,
                "slack_ts": final_slack_ts,
                "slack_delivered": slack_result.get("status") in ("posted", "updated"),
            }
            write_state_atomic(state_file, state_data)

            # Critical Gate: If Slack notification was requested but failed, withhold success marker and raise DeliveryError
            if notify_slack and not dry_run and slack_result.get("status") == "failed":
                raise DeliveryError(
                    f"Slack delivery failed: {slack_result.get('error')}. "
                    "Success marker withheld. Run with --redeliver to retry delivery without re-auditing."
                )

            # Write success marker ONLY after deliveries complete
            success_marker.write_text(f"PASS {now_utc_str}\n", encoding="utf-8")

        return result
    finally:
        if lock_fd is not None:
            try:
                fcntl.flock(lock_fd, fcntl.LOCK_UN)
                os.close(lock_fd)
            except Exception:
                pass


def main():
    # Diagnostic explain sub-handler
    if len(sys.argv) > 1 and sys.argv[1] == "explain":
        explain_parser = argparse.ArgumentParser(description="AppSumo Deal Decision Inspector")
        explain_parser.add_argument("slug_or_url", help="AppSumo deal slug or full URL")
        explain_parser.add_argument("--assets-file", default=str(DEFAULT_ASSETS_MD), help="Path to assets markdown")
        explain_parser.add_argument("--json", action="store_true", help="Output JSON format")
        exp_args = explain_parser.parse_args(sys.argv[2:])
        explain_deal(
            slug_or_url=exp_args.slug_or_url,
            assets_file=Path(exp_args.assets_file),
            json_output=exp_args.json,
        )
        return

    parser = argparse.ArgumentParser(description="AppSumo Weekly Buy Advisor")
    parser.add_argument("--explain", type=str, default="", help="Inspect and explain decision for a specific deal slug or URL")
    parser.add_argument("--assets-file", default=str(DEFAULT_ASSETS_MD), help="Path to appsumo_purchased_assets.md")
    parser.add_argument("--db-path", default=str(DEFAULT_APPSUMO_DB), help="Path to the local AppSumo SQLite snapshot")
    parser.add_argument("--notion-page-id", default=DEFAULT_NOTION_PAGE_ID, help="Target Notion Task Page ID")
    parser.add_argument("--limit", type=int, default=0, help="Number of deals to audit (0 fetches all, default: 0)")
    parser.add_argument("--scan-mode", default="all_catalog", choices=["all_catalog", "ideal"], help="Scan mode: all_catalog (default) or ideal")
    parser.add_argument("--dry-run", action="store_true", help="Audit without saving state or pushing Notion")
    parser.add_argument("--no-slack", action="store_true", help="Skip sending Slack summary notification")
    parser.add_argument("--redeliver", action="store_true", help="Re-deliver notifications from latest state/receipt without re-auditing")
    parser.add_argument("--export-ai-pool", action="store_true", help="Export objective hard-fact AI candidate pool from the latest SQLite snapshot")
    parser.add_argument("--apply-ai-verdict", type=str, default="", help="Apply an AI verdict JSON to Notion Zone 2/3 only")
    parser.add_argument("--legacy-slack", action="store_true", help="Opt into legacy keyword/rules pipeline and Slack delivery")
    parser.add_argument("--force", action="store_true", help="Bypass weekly success marker")
    parser.add_argument("--json", action="store_true", help="Emit raw JSON")

    args = parser.parse_args()

    if args.export_ai_pool and args.apply_ai_verdict:
        parser.error("--export-ai-pool and --apply-ai-verdict are mutually exclusive")

    if args.export_ai_pool:
        token = os.getenv("NOTION_TOKEN") or os.getenv("NOTION_API_KEY")
        if not token:
            env_path = Path.home() / ".gemini/antigravity/skills/notion-mcp-connector/.env"
            if env_path.exists():
                for line in env_path.read_text(encoding="utf-8").splitlines():
                    if line.startswith("NOTION_TOKEN=") or line.startswith("NOTION_API_KEY="):
                        token = line.split("=", 1)[1].strip().strip("\"'")
                        break
        directives = fetch_cloud_doc_directives(args.notion_page_id, token) if token and args.notion_page_id else {}
        result = export_ai_pool(Path(args.db_path), Path(DEFAULT_PURCHASES_MD), directives)
        print(json.dumps(result, ensure_ascii=False, separators=(",", ":")))
        return

    if args.apply_ai_verdict:
        result = apply_ai_verdict(Path(args.apply_ai_verdict), notion_page_id=args.notion_page_id)
        if args.json:
            print(json.dumps(result, ensure_ascii=False, separators=(",", ":")))
        else:
            print(f"AppSumo AI Pool verdict: {result['status']} (Zone 1 protected)")
        return

    if args.explain:
        explain_deal(
            slug_or_url=args.explain,
            assets_file=Path(args.assets_file),
            json_output=args.json,
        )
        return

    if args.redeliver:
        state_dir = Path(__file__).resolve().parent.parent / ".run/cadence" / CADENCE_ID
        res = redeliver_notifications(
            state_dir=state_dir,
            notion_page_id=args.notion_page_id,
            notify_slack=bool(args.legacy_slack and not args.no_slack),
        )
        if args.json:
            print(json.dumps(res, indent=2, ensure_ascii=False))
        else:
            print(f"=== AppSumo Weekly Buy Advisor ({res.get('status')}) ===")
            print(f"✅ Notifications redelivered successfully for {res.get('week_key')}.")
        return

    res = run_advisor(
        assets_file=Path(args.assets_file),
        notion_page_id=args.notion_page_id,
        limit=args.limit,
        scan_mode=args.scan_mode,
        dry_run=args.dry_run,
        as_json=args.json,
        force=args.force,
        notify_slack=bool(args.legacy_slack and not args.no_slack),
    )

    if args.json:
        print(json.dumps(res, indent=2, ensure_ascii=False))
    else:
        print(f"=== AppSumo Weekly Buy Advisor ({res.get('status')}) ===")
        if res.get("status") == "skipped":
            print(f"ℹ️ {res.get('message')}")
        else:
            declared = res.get("declared_total", res.get("audited_count", 0))
            scanned = res.get("scanned_deals", declared)
            complete_str = "完整走完零截断" if res.get("complete_pagination", True) else "⚠️ 分页存在截断"
            print(f"全量分页对账: 已扫描 {scanned} / 官方声明 {declared} 款 (审计 {res.get('audited_count', 0)} 款, {complete_str}, {res.get('requests_count', 1)} 批次请求)")
            print(f"已索引已购资产: {res.get('owned_assets_indexed', 0)} 款")
            print(f"推荐数量: {res.get('recommended_count', 0)} 款 | 拦截重复/低质: {res.get('rejected_count', 0)} 款")
            if res.get("status") == "no_purchase_needed":
                print("\n✅ 核心结论: 本周无须购买任何新 Deal！所有候选均与既有轮子功能重叠或不属于当前核心业务主线，坚决不推销重复轮子（0 采购推荐，保护注意力与资金）。")
            elif res.get("status") == "recommended":
                print("\n💡 发现以下填补空白能力的高分 Deal:")
                for item in res.get("recommended", []):
                    print(f" - {item['name']} (${item['price']}): {item['reason']}")
                    print(f"   链接: {item['url']}")


if __name__ == "__main__":
    main()
