# Optional MIDI export in the full image.
import sys
import verovio

source, target = sys.argv[1:]
toolkit = verovio.toolkit()
if not toolkit.loadFile(source) or not toolkit.renderToMIDIFile(target):
    sys.exit(1)
