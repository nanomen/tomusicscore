# Invoked by the Go worker in a separate, time-limited process.
import sys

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
        ImageOps.autocontrast(image.convert("L")).save(target, format="PNG")
elif mode == "midi":
    import verovio

    toolkit = verovio.toolkit()
    if not toolkit.loadFile(source) or not toolkit.renderToMIDIFile(target):
        sys.exit(1)
else:
    sys.exit(2)
