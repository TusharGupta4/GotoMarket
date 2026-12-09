"""Google Maps place discovery (ported from legacy leadgen/scrapers/google_maps.py).

Opens the Maps search for "<query> in <city>", scrolls the result feed, clicks
each listing and reads name, phone, website, address, category and rating with
the same fallback selectors as the legacy scraper. Returns raw places; the Go
side maps them to leads.

Deviation: the search URL is percent-encoded (legacy interpolated raw text).
"""

from __future__ import annotations

import logging
import re
from typing import Any
from urllib.parse import quote_plus

from ..browser import BrowserUnavailable
from ..engines import Deadline, Deps, _goto
from ..errors import ServiceError
from ..models import GoogleMapsRequest, GoogleMapsResult, MapPlace

logger = logging.getLogger("browser_service.scrapers.google_maps")


def search_url(query: str, city: str) -> str:
    return f"https://www.google.com/maps/search/{quote_plus(query)}+in+{quote_plus(city)}"


async def _text(locator: Any, wait_ms: int = 3000) -> str:
    try:
        if await locator.count() > 0:
            return (await locator.first.text_content(timeout=wait_ms) or "").strip()
    except Exception:  # noqa: S110 - a missing field is normal
        pass
    return ""


async def _attr(locator: Any, attr: str, wait_ms: int = 3000) -> str:
    try:
        if await locator.count() > 0:
            return (await locator.first.get_attribute(attr, timeout=wait_ms) or "").strip()
    except Exception:  # noqa: S110
        pass
    return ""


async def _aria(page: Any, keyword: str) -> str:
    try:
        el = page.locator(f'[aria-label*="{keyword}"]')
        if await el.count() > 0:
            label = await el.first.get_attribute("aria-label") or ""
            if keyword.lower() in ("phone", "call"):
                m = re.search(r"[\d\-\+\(\)\s]{7,}", label)
                if m:
                    return m.group().strip()
            return label
    except Exception:  # noqa: S110
        pass
    return ""


async def extract_place(page: Any) -> MapPlace:
    """Read the open place panel (legacy selector order)."""
    name = await _text(page.locator("h1")) or await _text(page.locator('[data-attrid="title"]'))

    phone = await _text(page.locator('[data-tooltip="Copy phone number"]'))
    if not phone:
        phone = await _aria(page, "Phone")
    if not phone:
        phone = (await _attr(page.locator('a[href^="tel:"]'), "href")).replace("tel:", "").strip()
    if not phone:
        for btn in (await page.locator('button[data-item-id*="phone"]').all())[:1]:
            try:
                phone = (await btn.text_content(timeout=2000) or "").strip()
            except Exception:  # noqa: S110
                pass

    website = (
        await _attr(page.locator('[data-tooltip="Open website"]'), "href")
        or await _attr(page.locator('a[aria-label*="Website"]'), "href")
        or await _attr(page.locator('a[data-item-id="authority"]'), "href")
    )
    address = await _text(page.locator('[data-tooltip="Copy address"]')) or await _aria(page, "Address")
    category = await _text(page.locator('button[jsaction*="category"]')) or await _text(
        page.locator('[class*="fontBodyMedium"] button')
    )
    rating = await _text(page.locator('[class*="fontDisplayLarge"]'), wait_ms=2000)
    return MapPlace(name=name, address=address, phone=phone, website=website, rating=rating, category=category)


_FAST_CARDS_JS = """
(maxResults) => {
  const feed = document.querySelector('[role="feed"]');
  if (!feed) return [];
  const anchors = Array.from(feed.querySelectorAll('a[href*="/maps/place/"]'));
  const out = [];
  const seen = new Set();
  for (const a of anchors) {
    if (out.length >= maxResults) break;
    const name = (a.getAttribute('aria-label') || a.textContent || '').trim();
    if (!name || seen.has(name)) continue;
    seen.add(name);
    const card = a.closest('[role="article"]') || a.parentElement?.parentElement || a.parentElement;
    const text = card ? (card.innerText || '') : '';
    const lines = text.split('\\n').map(s => s.trim()).filter(Boolean);
    let rating = '';
    let category = '';
    let address = '';
    let phone = '';
    let website = '';
    for (const line of lines) {
      if (!rating && /^\\d\\.\\d/.test(line)) {
        rating = line.slice(0, 3);
      } else if (!phone && /(\\+?\\d[\\d\\s\\-()]{6,}\\d)/.test(line)) {
        const m = line.match(/(\\+?\\d[\\d\\s\\-()]{6,}\\d)/);
        if (m) phone = m[1].trim();
      } else if (!category && line !== name && !line.includes('·') && line.length < 48 && !/^\\d/.test(line)) {
        category = line;
      } else if (!address && line !== name && line !== category && line.length > 6) {
        address = line;
      }
    }
    if (card) {
      for (const ext of card.querySelectorAll('a[href^="http"]')) {
        const href = ext.getAttribute('href') || '';
        if (href && !href.includes('google.com/maps') && !href.includes('google.com/search')
            && !href.includes('googleadservices.com') && !href.includes('/aclk')
            && !href.includes('google.com/url')) {
          website = href;
          break;
        }
      }
    }
    out.push({ name, address, phone, website, rating, category });
  }
  return out;
}
"""

# Cap slow per-card detail clicks when extract_cards_fast already has enough listings.
# Go enrichStage resolves official .ac.in/.edu.in domains in parallel afterward.
DEFAULT_DETAIL_CLICK_CAP = 3
FAST_CARDS_SKIP_CLICK_THRESHOLD = 8

_GOOGLE_REDIRECT_MARKERS = (
    "google.com/url",
    "googleadservices.com",
    "/aclk?",
    "google.com/maps",
    "google.com/search",
    "google.com/aclk",
)


def is_official_website_candidate(href: str) -> bool:
    """Reject Google redirect / ad URLs; keep real external institutional websites."""
    h = (href or "").strip().lower()
    if not h.startswith("http://") and not h.startswith("https://"):
        return False
    return not any(m in h for m in _GOOGLE_REDIRECT_MARKERS)


def sanitize_maps_website(href: str) -> str:
    return href.strip() if is_official_website_candidate(href) else ""


async def extract_cards_fast(page: Any, max_results: int) -> list[MapPlace]:
    """Single-DOM-pass extraction from [role=feed] cards without clicking each listing."""
    if not hasattr(page, "evaluate"):
        return []
    try:
        rows = await page.evaluate(_FAST_CARDS_JS, max_results)
    except Exception:  # noqa: S110
        return []
    out: list[MapPlace] = []
    for row in rows or []:
        if not isinstance(row, dict):
            continue
        name = str(row.get("name") or "").strip()
        if not name:
            continue
        out.append(
            MapPlace(
                name=name,
                address=str(row.get("address") or "").strip(),
                phone=str(row.get("phone") or "").strip(),
                website=sanitize_maps_website(str(row.get("website") or "")),
                rating=str(row.get("rating") or "").strip(),
                category=str(row.get("category") or "").strip(),
            )
        )
    return out


async def scrape(deps: Deps, req: GoogleMapsRequest, deadline: Deadline) -> GoogleMapsResult:
    url = search_url(req.query, req.city)
    places: list[MapPlace] = []
    errors = 0
    partial = False
    found = 0
    session = deps.proxy.open_session(deps.settings.max_download_bytes, upstream=req.upstream())
    pool = deps.stealth_pool if deps.stealth_pool is not None else deps.pool
    try:
        async with pool.page(session, locale="en-US") as page:
            await _goto(page, session, url, "domcontentloaded", deadline)
            await page.wait_for_timeout(1500)
            try:
                consent = page.locator('button:has-text("Accept all")')
                if await consent.count() > 0:
                    await consent.first.click()
                    await page.wait_for_timeout(800)
            except Exception:  # noqa: S110
                pass
            feed = page.locator('[role="feed"]')
            if await feed.count() > 0:
                for _ in range(3):
                    if deadline.left() < 6:
                        break
                    await feed.evaluate("el => el.scrollTop = el.scrollHeight")
                    await page.wait_for_timeout(1000)

            fast_cards = await extract_cards_fast(page, req.max_results)
            links = await page.locator('a[href*="/maps/place/"]').all()
            found = max(len(links), len(fast_cards))
            by_name: dict[str, MapPlace] = {c.name: c for c in fast_cards}

            # When fast cards already have enough listings, skip/capslow detail clicks
            # and let Go enrichStage resolve official institutional websites.
            detail_budget = DEFAULT_DETAIL_CLICK_CAP
            if len(fast_cards) >= FAST_CARDS_SKIP_CLICK_THRESHOLD:
                detail_budget = 0
            clicks = 0

            # Enrich cards that lack website/phone via click only while budget remains.
            for link in links[: req.max_results]:
                if clicks >= detail_budget:
                    break
                if deadline.left() < 6:
                    partial = True
                    break
                try:
                    label = (await link.get_attribute("aria-label", timeout=1500) or "").strip()
                    existing = by_name.get(label)
                    if existing and existing.website:
                        continue
                    await link.click()
                    clicks += 1
                    await page.wait_for_timeout(1000)
                    place = await extract_place(page)
                except Exception:
                    errors += 1
                    continue
                if not place.name:
                    continue
                place.website = sanitize_maps_website(place.website)
                if prev := by_name.get(place.name):
                    by_name[place.name] = MapPlace(
                        name=place.name,
                        address=place.address or prev.address,
                        phone=place.phone or prev.phone,
                        website=place.website or prev.website,
                        rating=place.rating or prev.rating,
                        category=place.category or prev.category,
                    )
                else:
                    by_name[place.name] = place
            places = list(by_name.values())[: req.max_results]
    except BrowserUnavailable as e:
        raise ServiceError("browser_unavailable") from e
    finally:
        deps.proxy.close_session(session)
    return GoogleMapsResult(
        source="google_maps",
        search_url=url,
        listings_found=found,
        places=places,
        errors=errors,
        partial=partial,
        elapsed_ms=deadline.elapsed_ms(),
    )
