import AVFoundation
import CoreGraphics
import Foundation
import ScreenCaptureKit

// Record one rectangle of a display to a movie, with the real cursor.
//   deskrec <out.mov> <x> <y> <width> <height> [fps] [seconds]
// The rectangle is in points in the global coordinate space; the movie is
// written at the display's native pixel density. Stops on SIGINT or SIGTERM
// and finishes the movie, so never kill it with -9.

let arguments = CommandLine.arguments
guard arguments.count >= 6,
      let x = Double(arguments[2]), let y = Double(arguments[3]),
      let width = Double(arguments[4]), let height = Double(arguments[5]) else {
  FileHandle.standardError.write("usage: deskrec out.mov x y width height [fps] [seconds]\n".data(using: .utf8)!)
  exit(2)
}
let fps = arguments.count > 6 ? Int(arguments[6]) ?? 60 : 60
let seconds = arguments.count > 7 ? Double(arguments[7]) ?? 0 : 0
let wanted = CGRect(x: x, y: y, width: width, height: height)

final class Recorder: NSObject, SCStreamOutput, SCStreamDelegate {
  let writer: AVAssetWriter
  let input: AVAssetWriterInput
  let adaptor: AVAssetWriterInputPixelBufferAdaptor
  var started = false
  var frames = 0

  init(url: URL, width: Int, height: Int, fps: Int) throws {
    try? FileManager.default.removeItem(at: url)
    writer = try AVAssetWriter(outputURL: url, fileType: .mov)
    input = AVAssetWriterInput(mediaType: .video, outputSettings: [
      AVVideoCodecKey: AVVideoCodecType.h264,
      AVVideoWidthKey: width,
      AVVideoHeightKey: height,
      AVVideoCompressionPropertiesKey: [
        AVVideoAverageBitRateKey: 60_000_000,
        AVVideoMaxKeyFrameIntervalKey: fps,
        AVVideoProfileLevelKey: AVVideoProfileLevelH264HighAutoLevel,
        AVVideoAllowFrameReorderingKey: true,
      ],
      AVVideoColorPropertiesKey: [
        AVVideoColorPrimariesKey: AVVideoColorPrimaries_ITU_R_709_2,
        AVVideoTransferFunctionKey: AVVideoTransferFunction_ITU_R_709_2,
        AVVideoYCbCrMatrixKey: AVVideoYCbCrMatrix_ITU_R_709_2,
      ],
    ])
    input.expectsMediaDataInRealTime = true
    adaptor = AVAssetWriterInputPixelBufferAdaptor(assetWriterInput: input, sourcePixelBufferAttributes: [
      kCVPixelBufferPixelFormatTypeKey as String: Int(kCVPixelFormatType_420YpCbCr8BiPlanarVideoRange),
      kCVPixelBufferWidthKey as String: width,
      kCVPixelBufferHeightKey as String: height,
      kCVPixelBufferIOSurfacePropertiesKey as String: [String: Any](),
    ])
    writer.add(input)
  }

  func stream(_ stream: SCStream, didOutputSampleBuffer sampleBuffer: CMSampleBuffer, of type: SCStreamOutputType) {
    guard type == .screen, sampleBuffer.isValid else { return }
    guard let attachments = CMSampleBufferGetSampleAttachmentsArray(sampleBuffer, createIfNecessary: false) as? [[SCStreamFrameInfo: Any]],
          let info = attachments.first,
          let raw = info[.status] as? Int,
          SCFrameStatus(rawValue: raw) == .complete,
          let buffer = CMSampleBufferGetImageBuffer(sampleBuffer) else { return }
    let time = CMSampleBufferGetPresentationTimeStamp(sampleBuffer)
    if !started {
      guard writer.startWriting() else { return }
      writer.startSession(atSourceTime: time)
      started = true
      print("first frame \(CVPixelBufferGetWidth(buffer))x\(CVPixelBufferGetHeight(buffer))")
      fflush(stdout)
    }
    guard input.isReadyForMoreMediaData else { return }
    if adaptor.append(buffer, withPresentationTime: time) { frames += 1 }
  }

  func stream(_ stream: SCStream, didStopWithError error: Error) {
    FileHandle.standardError.write("stream stopped: \(error)\n".data(using: .utf8)!)
  }
}

final class Stop {
  private let lock = NSLock()
  private var handler: (() -> Void)?
  private var fired = false

  func onFire(_ handler: @escaping () -> Void) {
    lock.lock()
    self.handler = handler
    let already = fired
    lock.unlock()
    if already { handler() }
  }

  func fire() {
    lock.lock()
    fired = true
    let handler = handler
    self.handler = nil
    lock.unlock()
    handler?()
  }
}

let stop = Stop()
var sources: [DispatchSourceSignal] = []
for number in [SIGINT, SIGTERM] {
  signal(number, SIG_IGN)
  let source = DispatchSource.makeSignalSource(signal: number, queue: .global())
  source.setEventHandler { stop.fire() }
  source.resume()
  sources.append(source)
}

Task {
  do {
    let content: SCShareableContent = try await withCheckedThrowingContinuation { continuation in
      SCShareableContent.getExcludingDesktopWindows(false, onScreenWindowsOnly: true) { content, error in
        if let content { continuation.resume(returning: content) }
        else { continuation.resume(throwing: error ?? NSError(domain: "deskrec", code: 2)) }
      }
    }
    guard let display = content.displays.first(where: { $0.frame.contains(CGPoint(x: wanted.midX, y: wanted.midY)) }) else {
      throw NSError(domain: "deskrec", code: 1,
                    userInfo: [NSLocalizedDescriptionKey: "no display holds that rectangle"])
    }
    let scale = Double(display.width) / display.frame.width
    let config = SCStreamConfiguration()
    config.sourceRect = wanted.offsetBy(dx: -display.frame.minX, dy: -display.frame.minY)
    config.width = Int((wanted.width * scale).rounded())
    config.height = Int((wanted.height * scale).rounded())
    config.minimumFrameInterval = CMTime(value: 1, timescale: CMTimeScale(fps))
    config.pixelFormat = kCVPixelFormatType_420YpCbCr8BiPlanarVideoRange
    config.showsCursor = true
    config.colorSpaceName = CGColorSpace.sRGB
    config.colorMatrix = CGDisplayStream.yCbCrMatrix_ITU_R_709_2
    config.queueDepth = 6

    let recorder = try Recorder(url: URL(fileURLWithPath: arguments[1]),
                                width: config.width, height: config.height, fps: fps)
    let stream = SCStream(filter: SCContentFilter(display: display, excludingWindows: []),
                          configuration: config, delegate: recorder)
    try stream.addStreamOutput(recorder, type: .screen, sampleHandlerQueue: DispatchQueue(label: "deskrec"))
    try await withCheckedThrowingContinuation { (continuation: CheckedContinuation<Void, Error>) in
      stream.startCapture { error in
        if let error { continuation.resume(throwing: error) } else { continuation.resume() }
      }
    }
    print("recording \(config.width)x\(config.height) at \(fps) fps to \(arguments[1])")
    fflush(stdout)

    if seconds > 0 {
      Task {
        try? await Task.sleep(nanoseconds: UInt64(seconds * 1_000_000_000))
        stop.fire()
      }
    }
    await withCheckedContinuation { (continuation: CheckedContinuation<Void, Never>) in
      stop.onFire { continuation.resume() }
    }

    try await withCheckedThrowingContinuation { (continuation: CheckedContinuation<Void, Error>) in
      stream.stopCapture { error in
        if let error { continuation.resume(throwing: error) } else { continuation.resume() }
      }
    }
    recorder.input.markAsFinished()
    await withCheckedContinuation { (continuation: CheckedContinuation<Void, Never>) in
      recorder.writer.finishWriting { continuation.resume() }
    }
    print("wrote \(recorder.frames) frames")
    exit(0)
  } catch {
    FileHandle.standardError.write("deskrec: \(error)\n".data(using: .utf8)!)
    exit(1)
  }
}
dispatchMain()
