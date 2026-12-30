import CoreGraphics
import Foundation

// Move the real macOS cursor so recorded clicks are visible.
//   cursor read
//   cursor glide <x> <y> [steps] [delayMs]
let args = CommandLine.arguments

func current() -> CGPoint {
  CGEvent(source: nil)?.location ?? .zero
}

func warp(_ point: CGPoint) {
  CGWarpMouseCursorPosition(point)
  CGAssociateMouseAndMouseCursorPosition(1)
}

if args.count >= 2, args[1] == "read" {
  let p = current()
  print("\(Int(p.x)) \(Int(p.y))")
} else if args.count >= 4, args[1] == "glide" {
  let from = current()
  let to = CGPoint(x: Double(args[2]) ?? 0, y: Double(args[3]) ?? 0)
  let steps = args.count > 4 ? Int(args[4]) ?? 20 : 20
  let delay = args.count > 5 ? (Double(args[5]) ?? 12) / 1000.0 : 0.012
  for i in 1...max(1, steps) {
    let t = Double(i) / Double(max(1, steps))
    let eased = t * t * (3 - 2 * t)
    warp(CGPoint(x: from.x + (to.x - from.x) * eased, y: from.y + (to.y - from.y) * eased))
    Thread.sleep(forTimeInterval: delay)
  }
} else {
  FileHandle.standardError.write("usage: cursor read | glide <x> <y> [steps] [delayMs]\n".data(using: .utf8)!)
  exit(2)
}
