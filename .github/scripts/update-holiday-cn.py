"""Regenerate the offline billing calendar from a tagged holiday-cn release."""

import json
import re
import sys
from datetime import date
from pathlib import Path
from urllib.request import urlopen


SNAPSHOT = Path("pkg/billingexpr/holiday-cn.json")
FIRST_YEAR = 2026  # First year with built-in DeepSeek peak pricing.


def calendar(release):
    if not re.fullmatch(r"[0-9]{4}\.[0-9]{2}\.[0-9]{2}", release):
        raise ValueError("Unexpected holiday-cn release tag")
    last_year = date.fromisoformat(release.replace(".", "-")).year + 1
    days = {}
    for year in range(FIRST_YEAR, last_year + 1):
        url = f"https://raw.githubusercontent.com/NateScarlet/holiday-cn/{release}/{year}.json"
        with urlopen(url, timeout=20) as response:
            data = json.load(response)
        if data["year"] != year:
            raise ValueError(f"Wrong calendar year in {url}")
        # Upstream publishes an empty placeholder before the next year's notice.
        if year == last_year and data["papers"] == [] and data["days"] == []:
            break
        if not data["papers"] or not data["days"]:
            raise ValueError(f"Missing holiday notice or dates in {url}")
        for entry in data["days"]:
            day = date.fromisoformat(entry["date"])
            off = entry["isOffDay"]
            # An announcement for January can include the preceding December.
            if day.year != year and (day.year != year - 1 or day.month != 12):
                raise ValueError(f"Unexpected date {day} in {url}")
            if not isinstance(off, bool) or (day in days and days[day] != off):
                raise ValueError(f"Invalid or conflicting day {day} in {url}")
            days[day] = off

    years = {}
    for day, off in sorted(days.items()):
        if off and day.year >= FIRST_YEAR:
            years.setdefault(str(day.year), []).append(day.isoformat())
    return years


if __name__ == "__main__":
    tag = sys.argv[1]
    years = calendar(tag)
    previous = json.loads(SNAPSHOT.read_text()) if SNAPSHOT.exists() else {}
    if not years or previous.get("years", {}).keys() - years.keys():
        raise ValueError("Refusing to drop a published calendar year")
    if years != previous.get("years"):
        SNAPSHOT.write_text(json.dumps({"release": tag, "years": years}, indent=2) + "\n")
