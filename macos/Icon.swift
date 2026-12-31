import AppKit

let target = URL(fileURLWithPath: CommandLine.arguments[1])
for pointSize in [16,32,128,256,512] {
    for scale in 1...2 {
        let pixels = pointSize * scale
        let space = CGColorSpaceCreateDeviceRGB()
        let ctx = CGContext(data: nil, width:pixels, height:pixels, bitsPerComponent:8, bytesPerRow:0, space:space, bitmapInfo:CGImageAlphaInfo.premultipliedLast.rawValue)!
        let s=CGFloat(pixels)/1024
        ctx.scaleBy(x:s,y:s)
        let box=CGRect(x:74,y:74,width:876,height:876)
        ctx.addPath(CGPath(roundedRect:box,cornerWidth:204,cornerHeight:204,transform:nil))
        ctx.clip()
        let gradient=CGGradient(colorsSpace:space,colors:[CGColor(red:0.06,green:0.72,blue:0.78,alpha:1),CGColor(red:0.03,green:0.22,blue:0.54,alpha:1)] as CFArray,locations:[0,1])!
        ctx.drawLinearGradient(gradient,start:CGPoint(x:260,y:970),end:CGPoint(x:850,y:90),options:[.drawsBeforeStartLocation,.drawsAfterEndLocation])
        ctx.setFillColor(CGColor(gray:1,alpha:0.97))
        ctx.fillEllipse(in:CGRect(x:244,y:617,width:536,height:173))
        for y: CGFloat in [580,397] {
            ctx.move(to:CGPoint(x:244,y:y))
            ctx.addCurve(to:CGPoint(x:780,y:y),control1:CGPoint(x:337,y:y-106),control2:CGPoint(x:687,y:y-106))
            ctx.addLine(to:CGPoint(x:780,y:y-94))
            ctx.addCurve(to:CGPoint(x:244,y:y-94),control1:CGPoint(x:780,y:y-224),control2:CGPoint(x:244,y:y-224))
            ctx.closePath()
            ctx.fillPath()
        }
        let png = NSBitmapImageRep(cgImage:ctx.makeImage()!).representation(using:.png,properties:[:])!
        let suffix = scale==2 ? "@2x" : ""
        try png.write(to:target.appendingPathComponent("icon_\(pointSize)x\(pointSize)\(suffix).png"))
    }
}
