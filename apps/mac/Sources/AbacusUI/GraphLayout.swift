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
    private let columns: [Int: [GraphNode]]
    private let obstacles: [(id: String, expanded: CGRect)]

    init(nodes: [GraphNode]) {
        self.nodes = nodes
        let minLayer = nodes.map(\.layer).min() ?? 0
        let byLayer = Dictionary(grouping: nodes, by: { $0.layer - minLayer })
        var rects: [String: CGRect] = [:]
        rects.reserveCapacity(nodes.count)
        var columns: [Int: [GraphNode]] = [:]
        columns.reserveCapacity(byLayer.count)
        var obstacles: [(id: String, expanded: CGRect)] = []
        obstacles.reserveCapacity(nodes.count)
        var maxX: CGFloat = 0, maxY: CGFloat = 0
        for (layer, group) in byLayer {
            let sorted = group.sorted { ($0.order, $0.id) < ($1.order, $1.id) }
            columns[layer] = sorted
            for (row, n) in sorted.enumerated() {
                let r = CGRect(x: Self.margin + CGFloat(layer) * (Self.nodeSize.width + Self.gap.width),
                               y: Self.margin + CGFloat(row) * (Self.nodeSize.height + Self.gap.height),
                               width: Self.nodeSize.width, height: Self.nodeSize.height)
                rects[n.id] = r
                obstacles.append((id: n.id, expanded: r.insetBy(dx: -GraphMetrics.edgeClearance, dy: -GraphMetrics.edgeClearance)))
                maxX = max(maxX, r.maxX); maxY = max(maxY, r.maxY)
            }
        }
        self.rects = rects
        self.columns = columns
        self.obstacles = obstacles
        size = CGSize(width: maxX + Self.margin, height: maxY + Self.margin)
    }

    func node(at p: CGPoint) -> GraphNode? {
        guard p.x.isFinite, p.y.isFinite,
              p.x >= Self.margin, p.y >= Self.margin,
              p.x < size.width - Self.margin, p.y < size.height - Self.margin
        else { return nil }
        let stepX = Self.nodeSize.width + Self.gap.width
        let stepY = Self.nodeSize.height + Self.gap.height
        let layer = Int((p.x - Self.margin) / stepX)
        let row = Int((p.y - Self.margin) / stepY)
        guard let column = columns[layer], row < column.count else { return nil }
        let candidate = column[row]
        return rects[candidate.id]?.contains(p) == true ? candidate : nil
    }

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
        if b.x > a.x + Self.gap.width / 2 {
            let curve = Self.curve(a, b)
            if let bounds = Self.bounds(of: curve) {
                let blocked = obstacles.contains { item in
                    item.id != e.from && item.id != e.to
                        && item.expanded.maxX > bounds.minX && item.expanded.minX <= bounds.maxX
                        && item.expanded.maxY > bounds.minY && item.expanded.minY <= bounds.maxY
                        && Self.crosses(curve, item.expanded)
                }
                if !blocked { return curve }
            }
        }
        let y = GraphMetrics.laneTop + CGFloat(lane % GraphMetrics.laneCount) * GraphMetrics.laneSpacing
        let reach = min(Self.gap.width, Self.margin) / 2 // inside the gap, and inside the canvas margin at either end
        let out = a.x + reach, back = b.x - reach
        return [a, CGPoint(x: out, y: a.y), CGPoint(x: out, y: y), CGPoint(x: back, y: y), CGPoint(x: back, y: b.y), b]
    }

    /// Every edge's route; the edges that take the lane are spread over a few lanes so they do not overdraw each other.
    func routes(_ edges: [GraphEdge]) -> [[CGPoint]] {
        var lane = 0
        var out: [[CGPoint]] = []
        out.reserveCapacity(edges.count)
        for e in edges {
            guard let r = route(e, lane: lane) else { continue }
            if r.count == GraphMetrics.laneRoutePoints { lane += 1 }
            out.append(r)
        }
        return out
    }

    static func curve(_ a: CGPoint, _ b: CGPoint) -> [CGPoint] {
        let dx = max(GraphMetrics.minCurve, abs(b.x - a.x) / 2)
        let c1 = CGPoint(x: a.x + dx, y: a.y), c2 = CGPoint(x: b.x - dx, y: b.y)
        let steps = GraphMetrics.curveSteps
        let invSteps = 1 / CGFloat(steps)
        var points: [CGPoint] = []
        points.reserveCapacity(steps + 1)
        for i in 0...steps {
            let t = CGFloat(i) * invSteps, u = 1 - t
            let u2 = u * u, t2 = t * t
            let x = u2 * u * a.x + 3 * u2 * t * c1.x + 3 * u * t2 * c2.x + t2 * t * b.x
            let y = u2 * u * a.y + 3 * u2 * t * c1.y + 3 * u * t2 * c2.y + t2 * t * b.y
            points.append(CGPoint(x: x, y: y))
        }
        return points
    }

    private static func bounds(of points: [CGPoint]) -> (minX: CGFloat, maxX: CGFloat, minY: CGFloat, maxY: CGFloat)? {
        guard let first = points.first else { return nil }
        var minX = first.x, maxX = first.x, minY = first.y, maxY = first.y
        for p in points.dropFirst() {
            if p.x < minX { minX = p.x }
            if p.x > maxX { maxX = p.x }
            if p.y < minY { minY = p.y }
            if p.y > maxY { maxY = p.y }
        }
        return (minX, maxX, minY, maxY)
    }

    /// Whether any part of the polyline passes through the rectangle.
    static func crosses(_ points: [CGPoint], _ r: CGRect) -> Bool {
        guard points.count >= 2, !r.isNull, !r.isEmpty else { return false }
        let rMinX = r.minX, rMaxX = r.maxX, rMinY = r.minY, rMaxY = r.maxY
        for idx in 0..<(points.count - 1) {
            let p = points[idx], q = points[idx + 1]
            if max(p.x, q.x) < rMinX || min(p.x, q.x) >= rMaxX || max(p.y, q.y) < rMinY || min(p.y, q.y) >= rMaxY {
                continue
            }
            let dx = q.x - p.x, dy = q.y - p.y
            for i in 0...8 {
                let t = CGFloat(i) / 8
                let x = p.x + dx * t
                let y = p.y + dy * t
                if x >= rMinX && x < rMaxX && y >= rMinY && y < rMaxY { return true }
            }
        }
        return false
    }
}
