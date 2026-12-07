# Invoked by the Go worker in a separate, time-limited process.
import math
import statistics
import sys


def small_staff_spacing(gray):
    from PIL import Image

    # Average narrow vertical strips so stems and text have little weight,
    # while the five parallel lines of even a slightly tilted staff survive.
    width, height = gray.size
    spacing = []
    for column in (1, 3, 5, 7, 9):
        x = width * column // 10
        half = max(1, width // 50)
        strip = gray.crop((max(0, x - half), 0, min(width, x + half + 1), height))
        profile = strip.resize((1, height), Image.Resampling.BOX).tobytes()
        centers = []
        start = 0
        for y, value in enumerate(profile):
            if value < 160:
                if y == 0 or profile[y - 1] >= 160:
                    start = y
                if y - start <= 5 and (y + 1 == height or profile[y + 1] >= 160):
                    centers.append((start + y) / 2)
        matches = []
        for i in range(4, len(centers)):
            group = centers[i - 4:i + 1]
            gap = (group[-1] - group[0]) / 4
            tolerance = max(0.85, gap * 0.10)
            if 3 <= gap <= 64 and all(
                abs(group[j] - group[0] - j * gap) <= tolerance for j in (1, 2, 3)
            ):
                matches.append(gap)
        if matches:
            spacing.append(statistics.median(matches))
    if len(spacing) >= 3:
        gap = statistics.median(spacing)
        if gap < 15 and sum(abs(sample - gap) <= 1 for sample in spacing) >= 3:
            return gap
    return None


mode, source, target = sys.argv[1:]
if mode == "photo":
    from PIL import Image, ImageOps

    with Image.open(source, formats=["JPEG", "PNG"]) as image:
        if image.width * image.height > 48_000_000 or max(image.size) > 32_767:
            sys.exit(3)
        image = ImageOps.exif_transpose(image)
        if "A" in image.getbands() or "transparency" in image.info:
            rgba = image.convert("RGBA")
            image = Image.new("RGB", rgba.size, "white")
            image.paste(rgba, mask=rgba.getchannel("A"))
        gray = ImageOps.autocontrast(image.convert("L"))
        spacing = small_staff_spacing(gray)
        if spacing:
            # Integer enlargement keeps the same sampling grid across the staff.
            scale = min(
                math.ceil(20 / spacing), 4, math.sqrt(48_000_000 / (gray.width * gray.height)),
                32_767 / max(gray.size),
            )
            if scale > 1:
                size = (int(gray.width * scale), int(gray.height * scale))
                gray = gray.resize(size, Image.Resampling.LANCZOS)
            print("small-staff")
        gray.save(target, format="PNG")
elif mode == "midi":
    import verovio

    toolkit = verovio.toolkit()
    if not toolkit.loadFile(source) or not toolkit.renderToMIDIFile(target):
        sys.exit(1)
else:
    sys.exit(2)
