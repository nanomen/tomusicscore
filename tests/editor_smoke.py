"""Check a visual MusicXML edit and its round trip in the running service."""
import os
import sys
from tempfile import TemporaryDirectory
from pathlib import Path
from xml.etree import ElementTree
from playwright.sync_api import expect, sync_playwright


def check(base_url):
    with sync_playwright() as playwright, TemporaryDirectory() as temp:
        browser = playwright.chromium.launch(executable_path=os.getenv("CHROMIUM_PATH"))
        page = browser.new_page(accept_downloads=True)
        page.goto(base_url.rstrip("/") + "/editor?example=1")
        title = page.locator("#selection-title")
        expect(title).to_have_text("До 4", timeout=30000)

        page.locator("#step").select_option("F")
        page.locator("#alter").select_option("1")
        page.locator("#rhythm").select_option("eighth")
        page.locator("#dot").check()
        page.locator("#apply-note").click()
        expect(title).to_have_text("Фа♯ 4")
        page.locator("#play").click()
        expect(page.locator("#play")).to_have_text("Пауза")
        page.locator("#stop").click()

        with page.expect_download() as download:
            page.locator("#download").click()
        file = Path(temp) / "edited.musicxml"
        download.value.save_as(file)
        doc = ElementTree.parse(file)
        measures = doc.findall("part/measure")
        note = measures[0].find("note")
        assert note.findtext("pitch/step") == "F" and note.findtext("pitch/alter") == "1"
        assert note.findtext("type") == "eighth" and note.find("dot") is not None
        # A dotted eighth needs four divisions per quarter in this example.
        assert measures[0].findtext("attributes/divisions") == "4"
        assert note.findtext("duration") == "3"
        assert measures[1].findtext("attributes/divisions") == "1"

        page.reload()
        expect(title).to_have_text("До 4", timeout=30000)
        page.locator("#open").set_input_files(file)
        expect(title).to_have_text("Фа♯ 4")
        browser.close()


if __name__ == "__main__":
    check(sys.argv[1] if len(sys.argv) > 1 else "http://127.0.0.1:3000")
