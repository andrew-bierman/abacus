import AbacusKit
import CoreGraphics
import Foundation

/// Where each task sits on the dependency canvas: layers left to right (as core ordered them), the order
/// within a layer top to bottom. Pure and deterministic, so it can be tested without a window.
struct GraphLayout {
    static let nodeSize = CGSize(width: 190, height: 52)
    static let gap = CGSize(width: 72, height: 20)
    static let margin: CGFloat = 24

    let rects: [String: CGRect]
    let nodes: [GraphNode]
    let size: CGSize

    init(nodes: [GraphNode]) {
        self.nodes = nodes
        let minLayer = nodes.map(\.layer).min() ?? 0
        let byLayer = Dictionary(grouping: nodes, by: { $0.layer - minLayer })
        var rects: [String: CGRect] = [:]
        var maxX: CGFloat = 0, maxY: CGFloat = 0
        for (layer, group) in byLayer {
            let sorted = group.sorted { ($0.order, $0.id) < ($1.order, $1.id) }
            for (row, n) in sorted.enumerated() {
                let r = CGRect(x: Self.margin + CGFloat(layer) * (Self.nodeSize.width + Self.gap.width),
                               y: Self.margin + CGFloat(row) * (Self.nodeSize.height + Self.gap.height),
                               width: Self.nodeSize.width, height: Self.nodeSize.height)
                rects[n.id] = r
                maxX = max(maxX, r.maxX); maxY = max(maxY, r.maxY)
            }
        }
        self.rects = rects
        size = CGSize(width: maxX + Self.margin, height: maxY + Self.margin)
    }

    func node(at p: CGPoint) -> GraphNode? { nodes.first { rects[$0.id]?.contains(p) == true } }

    /// From the right edge of the task that holds back to the left edge of the task it holds back.
    func endpoints(_ e: GraphEdge) -> (CGPoint, CGPoint)? {
        guard let a = rects[e.from], let b = rects[e.to] else { return nil }
        return (CGPoint(x: a.maxX, y: a.midY), CGPoint(x: b.minX, y: b.midY))
    }
}
