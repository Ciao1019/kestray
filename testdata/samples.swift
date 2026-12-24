// macOS-only fixtures for the opt-in integration test. The PDF has one
// selectable page and one raster-only page containing the same test screenshot.
import AppKit
let dir = URL(fileURLWithPath: CommandLine.arguments[1])
func save(_ name: String, size: NSSize, draw: () -> Void) throws -> NSImage {
    let image = NSImage(size: size)
    image.lockFocus()
    NSColor.white.setFill()
    NSRect(origin: .zero, size: size).fill()
    draw()
    image.unlockFocus()
    let bitmap = NSBitmapImageRep(data: image.tiffRepresentation!)!
    try bitmap.representation(using: .png, properties: [:])!.write(to: dir.appendingPathComponent(name))
    return image
}

for circle in [true, false] {
    _ = try save(circle ? "alpha.png" : "beta.png", size: NSSize(width: 512, height: 512)) {
        (circle ? NSColor.red : NSColor.blue).setFill()
        let rect = NSRect(x: 85, y: 85, width: 342, height: 342)
        if circle { NSBezierPath(ovalIn: rect).fill() } else { rect.fill() }
    }
}

let attrs: [NSAttributedString.Key: Any] = [.font: NSFont.systemFont(ofSize: 58), .foregroundColor: NSColor.black]
var box = CGRect(x: 0, y: 0, width: 1000, height: 420)
let screenshot = try save("vision.png", size: box.size) {
    ("Kestray Hello 2026" as NSString).draw(at: NSPoint(x: 56, y: 250), withAttributes: attrs)
    ("本地全文搜索 测试截图" as NSString).draw(at: NSPoint(x: 56, y: 132), withAttributes: attrs)
}

let context = CGContext(dir.appendingPathComponent("pages.pdf") as CFURL, mediaBox: &box, nil)!
NSGraphicsContext.current = NSGraphicsContext(cgContext: context, flipped: false)
context.beginPDFPage(nil)
("第一页 产品需求" as NSString).draw(at: NSPoint(x: 55, y: 250), withAttributes: attrs)
context.endPDFPage()
context.beginPDFPage(nil)
screenshot.draw(in: box)
context.endPDFPage()
context.closePDF()
