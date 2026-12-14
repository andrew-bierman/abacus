import AbacusKit
import CoreGraphics
import Foundation

/// Where each task sits on the dependency canvas: layers left to right (as core ordered them), the order
/// within a layer top to bottom. Pure and deterministic, so it can be tested without a window.
struct GraphLayout {
    static let nodeSize = GraphMetrics.nodeSize
    static let gap = GraphMetrics.gap
    static let margin = GraphMetrics.margin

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

    /// The line an edge is drawn along, as points: a smooth curve when nothing is in the way, otherwise a path that
    /// leaves through the gap after the source, runs along a lane above every task and comes down in the gap before the
    /// target. Back edges (a cycle) and edges that would cross a task always take the lane, so no line crosses a label.
    func route(_ e: GraphEdge, lane: Int) -> [CGPoint]? {
        guard let (a, b) = endpoints(e) else { return nil }
        let curve = Self.curve(a, b)
        let blocked = rects.contains { id, r in
            id != e.from && id != e.to && Self.crosses(curve, r.insetBy(dx: -GraphMetrics.edgeClearance, dy: -GraphMetrics.edgeClearance))
        }
        if b.x > a.x + Self.gap.width / 2 && !blocked { return curve }
        let y = GraphMetrics.laneTop + CGFloat(lane % GraphMetrics.laneCount) * GraphMetrics.laneSpacing
        let reach = min(Self.gap.width, Self.margin) / 2 // inside the gap, and inside the canvas margin at either end
        let out = a.x + reach, back = b.x - reach
        return [a, CGPoint(x: out, y: a.y), CGPoint(x: out, y: y), CGPoint(x: back, y: y), CGPoint(x: back, y: b.y), b]
    }

    /// Every edge's route; the edges that take the lane are spread over a few lanes so they do not overdraw each other.
    func routes(_ edges: [GraphEdge]) -> [[CGPoint]] {
        var lane = 0
        return edges.compactMap { e in
            guard let r = route(e, lane: lane) else { return nil }
            if r.count == GraphMetrics.laneRoutePoints { lane += 1 }
            return r
        }
    }

    static func curve(_ a: CGPoint, _ b: CGPoint) -> [CGPoint] {
        let dx = max(GraphMetrics.minCurve, abs(b.x - a.x) / 2)
        let c1 = CGPoint(x: a.x + dx, y: a.y), c2 = CGPoint(x: b.x - dx, y: b.y)
        return (0...GraphMetrics.curveSteps).map { i in
            let t = CGFloat(i) / CGFloat(GraphMetrics.curveSteps), u = 1 - t
            let x = u * u * u * a.x + 3 * u * u * t * c1.x + 3 * u * t * t * c2.x + t * t * t * b.x
            let y = u * u * u * a.y + 3 * u * u * t * c1.y + 3 * u * t * t * c2.y + t * t * t * b.y
            return CGPoint(x: x, y: y)
        }
    }

    /// Whether any part of the polyline passes through the rectangle.
    static func crosses(_ points: [CGPoint], _ r: CGRect) -> Bool {
        zip(points, points.dropFirst()).contains { p, q in
            (0...8).contains { i in
                let t = CGFloat(i) / 8
                return r.contains(CGPoint(x: p.x + (q.x - p.x) * t, y: p.y + (q.y - p.y) * t))
            }
        }
    }
}
