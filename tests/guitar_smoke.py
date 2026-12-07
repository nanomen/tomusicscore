"""Exercise note/chord annotations in the browser, including an annotated XML round trip."""
import os
import sys
from pathlib import Path
from tempfile import TemporaryDirectory
from xml.etree import ElementTree as ET

from playwright.sync_api import expect, sync_playwright


def check(base_url):
    with sync_playwright() as playwright, TemporaryDirectory() as tmp:
        browser = playwright.chromium.launch(executable_path=os.getenv("CHROMIUM_PATH"))
        page = browser.new_page(accept_downloads=True)
        page.goto(base_url.rstrip("/") + "/editor?example=guitar")
        sheet = page.frame_locator("#sheet")

        def label(note_id):
            return sheet.locator(f'g.guitar-symbol[data-note-id="{note_id}"] .syl text')

        expect(label("melody-1")).to_have_text("E", timeout=30000)
        expect(label("melody-2")).to_have_text("G")
        expect(label("melody-3")).to_have_text("B")
        expect(page.locator("#guitar-pitch")).to_contain_text("E4 · 1-я струна, открытая")
        expect(label("em-E")).to_have_text("Em")
        expect(label("ce-E")).to_have_text("C/E")
        expect(sheet.locator('[data-note-id="em-E"] rect.chord-box')).to_have_count(1)
        expect(sheet.locator('[data-note-id="melody-1"] rect.chord-box')).to_have_count(0)
        label("em-E").click()
        assert page.locator("#guitar-frets td").all_text_contents() == ["0", "2", "2", "0", "0", "0"]
        label("d7-f").click()
        expect(label("d7-f")).to_have_text("F#")
        expect(page.locator("#guitar-chord")).to_have_text("Аккорд из партитуры · D7/F#")

        page.locator("#guitar-mode").uncheck()
        expect(sheet.locator("g.guitar-symbol")).to_have_count(0)
        expect(page.locator("#guitar-hint")).to_be_hidden()
        page.locator("#guitar-mode").check()
        expect(label("em-E")).to_be_visible()
        sheet.locator("#em-G .notehead").click()
        page.locator("#alter").select_option("1")
        page.locator("#apply-note").click()
        expect(label("em-E")).to_have_text("E")
        page.locator("#undo").click()
        expect(label("em-E")).to_have_text("Em")

        for button, with_labels in [("#download", False), ("#guitar-download", True)]:
            with page.expect_download() as saved:
                page.locator(button).click()
            path = Path(tmp) / saved.value.suggested_filename
            saved.value.save_as(path)
            doc = ET.parse(path)
            lyrics = doc.findall('.//lyric[@name="tomusicscore guitar"]/text')
            assert bool(lyrics) == with_labels
            assert doc.find('.//note[@id="em-G"]/pitch/step').text == "G"
            if with_labels:
                assert sum(lyric.text == "Em" for lyric in lyrics) == 1
                page.locator("#open").set_input_files(path)
                expect(page.locator("#filename")).to_have_text(path.name)
                expect(sheet.locator("g.guitar-symbol")).to_have_count(len(lyrics))
                expect(sheet.locator("g.verse")).to_have_count(len(lyrics))
        # Import an older release's annotations, then export from the new editor.
        legacy = Path(tmp) / "legacy.musicxml"
        legacy.write_text(path.read_text().replace('name="tomusicscore guitar"', 'name="Partitura guitar"'))
        page.locator("#open").set_input_files(legacy)
        expect(page.locator("#filename")).to_have_text(legacy.name)
        expect(sheet.locator("g.verse")).to_have_count(len(lyrics))
        with page.expect_download() as migrated:
            page.locator("#download").click()
        migrated_file = Path(tmp) / migrated.value.suggested_filename
        migrated.value.save_as(migrated_file)
        migrated_doc = ET.parse(migrated_file)
        assert len(migrated_doc.findall('.//lyric[@name="tomusicscore guitar"]')) == len(lyrics)
        assert not migrated_doc.findall('.//lyric[@name="Partitura guitar"]')
        browser.close()


if __name__ == "__main__":
    check(sys.argv[1] if len(sys.argv) > 1 else "http://127.0.0.1:3000")
