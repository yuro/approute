import AppKit
import Foundation

guard CommandLine.arguments.count == 2 else {
    fputs("usage: make_icon.swift <AppIcon.iconset>\n", stderr)
    exit(2)
}

let iconsetURL = URL(fileURLWithPath: CommandLine.arguments[1], isDirectory: true)
try FileManager.default.createDirectory(at: iconsetURL, withIntermediateDirectories: true)

func renderPNG(pixelSize: Int) throws -> Data {
    guard let rep = NSBitmapImageRep(
        bitmapDataPlanes: nil,
        pixelsWide: pixelSize,
        pixelsHigh: pixelSize,
        bitsPerSample: 8,
        samplesPerPixel: 4,
        hasAlpha: true,
        isPlanar: false,
        colorSpaceName: .deviceRGB,
        bytesPerRow: 0,
        bitsPerPixel: 0
    ) else {
        throw NSError(domain: "AppRouteIcon", code: 1)
    }
    rep.size = NSSize(width: pixelSize, height: pixelSize)

    NSGraphicsContext.saveGraphicsState()
    NSGraphicsContext.current = NSGraphicsContext(bitmapImageRep: rep)
    guard let context = NSGraphicsContext.current?.cgContext else {
        throw NSError(domain: "AppRouteIcon", code: 2)
    }
    let canvas = CGFloat(pixelSize)
    let scale = canvas / 1024.0
    context.clear(CGRect(x: 0, y: 0, width: canvas, height: canvas))
    context.setAllowsAntialiasing(true)
    context.setShouldAntialias(true)

    let inset = 72.0 * scale
    let body = NSBezierPath(
        roundedRect: NSRect(x: inset, y: inset, width: canvas - inset * 2, height: canvas - inset * 2),
        xRadius: 220 * scale,
        yRadius: 220 * scale
    )
    let gradient = NSGradient(colors: [
        NSColor(srgbRed: 0.10, green: 0.39, blue: 0.96, alpha: 1),
        NSColor(srgbRed: 0.00, green: 0.69, blue: 0.63, alpha: 1)
    ])
    gradient?.draw(in: body, angle: -45)

    NSColor.white.withAlphaComponent(0.18).setStroke()
    body.lineWidth = 7 * scale
    body.stroke()

    let origin = NSPoint(x: 310 * scale, y: 512 * scale)
    let upper = NSPoint(x: 694 * scale, y: 684 * scale)
    let lower = NSPoint(x: 694 * scale, y: 340 * scale)

    let branch = NSBezierPath()
    branch.lineWidth = 64 * scale
    branch.lineCapStyle = .round
    branch.lineJoinStyle = .round
    branch.move(to: origin)
    branch.curve(
        to: upper,
        controlPoint1: NSPoint(x: 430 * scale, y: 512 * scale),
        controlPoint2: NSPoint(x: 520 * scale, y: 684 * scale)
    )
    branch.move(to: origin)
    branch.curve(
        to: lower,
        controlPoint1: NSPoint(x: 430 * scale, y: 512 * scale),
        controlPoint2: NSPoint(x: 520 * scale, y: 340 * scale)
    )
    NSColor.white.withAlphaComponent(0.97).setStroke()
    branch.stroke()

    let nodes: [(NSPoint, CGFloat)] = [(origin, 78), (upper, 66), (lower, 66)]
    for (point, radius) in nodes {
        let rect = NSRect(
            x: point.x - radius * scale,
            y: point.y - radius * scale,
            width: radius * 2 * scale,
            height: radius * 2 * scale
        )
        NSColor.white.setFill()
        NSBezierPath(ovalIn: rect).fill()
    }

    let accents: [(NSPoint, CGFloat, NSColor)] = [
        (origin, 28, NSColor(srgbRed: 0.10, green: 0.46, blue: 0.94, alpha: 1)),
        (upper, 24, NSColor(srgbRed: 0.00, green: 0.69, blue: 0.63, alpha: 1)),
        (lower, 24, NSColor(srgbRed: 0.00, green: 0.69, blue: 0.63, alpha: 1))
    ]
    for (point, radius, color) in accents {
        let rect = NSRect(
            x: point.x - radius * scale,
            y: point.y - radius * scale,
            width: radius * 2 * scale,
            height: radius * 2 * scale
        )
        color.setFill()
        NSBezierPath(ovalIn: rect).fill()
    }

    context.flush()
    NSGraphicsContext.restoreGraphicsState()

    guard let data = rep.representation(using: .png, properties: [:]) else {
        throw NSError(domain: "AppRouteIcon", code: 3)
    }
    return data
}

let sizes = [16, 32, 64, 128, 256, 512, 1024]
var rendered: [Int: Data] = [:]
for size in sizes {
    rendered[size] = try renderPNG(pixelSize: size)
}

let mappings: [(String, Int)] = [
    ("icon_16x16.png", 16),
    ("icon_16x16@2x.png", 32),
    ("icon_32x32.png", 32),
    ("icon_32x32@2x.png", 64),
    ("icon_128x128.png", 128),
    ("icon_128x128@2x.png", 256),
    ("icon_256x256.png", 256),
    ("icon_256x256@2x.png", 512),
    ("icon_512x512.png", 512),
    ("icon_512x512@2x.png", 1024)
]
for (name, size) in mappings {
    guard let data = rendered[size] else { continue }
    try data.write(to: iconsetURL.appendingPathComponent(name))
}
