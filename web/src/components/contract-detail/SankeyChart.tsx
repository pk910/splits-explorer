import React, { useEffect, useRef } from 'react'

import * as d3 from 'd3'
import {
  sankey as d3Sankey,
  SankeyNode,
  SankeyLink,
  SankeyExtraProperties,
} from 'd3-sankey'
import _ from 'lodash'

import { IAddress } from '~/types'

type Link = SankeyLink<SankeyExtraProperties, SankeyExtraProperties>
type Node = SankeyNode<SankeyExtraProperties, SankeyExtraProperties>
type SankeyDataItem = {
  source: number
  target: number
  value: number
}
type SankeyDataIDItem = {
  source: string
  target: string
  value: number
}
type Recipientish = {
  address?: IAddress
  ownership: number
  label?: string
}

/* 
  Replacement for sankeyLinkHorizontal that uses
  a shape comprised of 2 bezier curves for the link
  rather than a single stroke with stroke width..
  
  
  Code found here
  https://observablehq.com/@enjalot/weird-sankey-links
*/
const scale = 4
function sankeyLinkPath(link: Link, shiftSourceY = 0, overrideSourceY = -1) {
  const offset = 0
  // const sy0 = link.y0 - link.width / 2
  // const sy1 = link.y0 + link.width / 2
  const sx = (link.source as Node).x1 ?? 0
  const tx = ((link.target as Node).x0 ?? 0) + 1
  const linkWidth = Math.max(1, link.width ?? 1)

  // s refers to "source" and t refers to target
  // a single sankey link is a bezier curve
  // from the source (sx, sy) to target (tx, ty)
  // these coordinates are calculated by d3-sankey.

  // if we want, we can explicity set the sourceY,
  // i.e. if we wanted all the lines to start from the
  // center of the chart
  const sourceY = overrideSourceY > 0 ? overrideSourceY : (link.y0 ?? 0)

  // Instead of a single line, we are building an actual shape here,
  // so instead of (sx, sy) -> (tx, ty) we want to expand that line
  // into 2 lines: (sx, sy0) -> (tx, ty0) and (sx, sy1) -> (tx, ty1).
  // Later, we will connect them and shade in the shape.
  // since we know what the link width should be (calculated by d3-sankey)
  // we can just add half the linkWidth in either direction.
  // Here I am also allowing an arbitrary tranformation of the source node,
  // i.e. if we wanted to move the source close to the center.
  const y0Unscaled = sourceY - linkWidth / 2 + shiftSourceY
  const y1Unscaled = sourceY + linkWidth / 2 + shiftSourceY
  const ty0 = (link.y1 ?? 0) - linkWidth / 2
  const ty1 = (link.y1 ?? 0) + linkWidth / 2

  // in this step, I am scaling the source y values
  // so that the source link width can actually be smaller
  // than the target link width (a funnel effect)
  const sy0 = y0Unscaled + (250 - y0Unscaled) / scale
  const sy1 = y1Unscaled + (250 - y1Unscaled) / scale

  // Drawing a closed shape with 2 bezier curves in
  // useful reading here: https://medium.com/@jvaclavik/how-we-implemented-svg-arrows-in-react-bezier-curve-892a330bd549
  const halfx = (tx - sx) / 2
  const path = d3.path()
  path.moveTo(sx, sy0)

  let cpx1 = sx + halfx
  let cpy1 = sy0 + offset
  let cpx2 = sx + halfx
  let cpy2 = ty0 - offset
  path.bezierCurveTo(cpx1, cpy1, cpx2, cpy2, tx, ty0)
  path.lineTo(tx, ty1)

  cpx1 = sx + halfx
  cpy1 = ty1 - offset
  cpx2 = sx + halfx
  cpy2 = sy1 + offset
  path.bezierCurveTo(cpx1, cpy1, cpx2, cpy2, sx, sy1)
  path.lineTo(sx, sy0)
  return path.toString()
}

function sankeyLinkLine(
  link: SankeyLink<SankeyExtraProperties, SankeyExtraProperties>,
  shiftSourceY = 0,
  overrideSourceY = -1,
) {
  const offset = 0
  const sx = (link.source as Node).x1 ?? 0
  const tx = ((link.target as Node).x0 ?? 0) + 1
  const sourceY = overrideSourceY > 0 ? overrideSourceY : (link.y0 ?? 0)
  const y0Unscaled = sourceY + shiftSourceY

  const sy0 = y0Unscaled + (250 - y0Unscaled) / scale

  const ty0 = link.y1 ?? 0

  const halfx = (tx - sx) / 2

  const path = d3.path()
  path.moveTo(sx, sy0)

  const cpx1 = sx + halfx
  const cpy1 = sy0 + offset
  const cpx2 = sx + halfx
  const cpy2 = ty0 - offset
  path.bezierCurveTo(cpx1, cpy1, cpx2, cpy2, tx, ty0)
  path.lineTo(tx, ty0)

  return path.toString()
}

const SankeyChart = ({
  recipients = [],
  animate = false,
  otherRecipients = [],
}: {
  recipients: Recipientish[]
  animate: boolean
  otherRecipients: Recipientish[]
}) => {
  const ref = useRef<SVGSVGElement>(null)

  useEffect(() => {
    if (!recipients.length) {
      return
    }
    const svgEl = ref.current

    const margin = { top: 0, right: 36, bottom: 0, left: 0 }
    const width = 500 - margin.left - margin.right
    const height = 500 - margin.top - margin.bottom

    const svg = d3
      .select(ref.current)
      .append('g')
      .attr('transform', 'translate(' + margin.left + ',' + margin.top + ')')

    // if there are "other recipients", the we will aggregate
    // their share amount and create one additional SankeyNode
    // with that aggreagate amount
    const otherRecipientsShare = otherRecipients.reduce(
      (acc, a) => acc + a.ownership,
      0,
    )
    //dynamically calculate padding based on number of recpients
    const padding = otherRecipientsShare
      ? Math.max(10, 160 - (recipients.length + 1) * 20)
      : Math.max(10, 160 - recipients.length * 20)
    const sankey = d3Sankey()
      .nodeWidth(36)
      .nodePadding(padding)
      .size([width, height])

    const totalOwnership = _.sumBy(recipients, 'ownership')
    const data: SankeyDataIDItem[] = recipients.map(
      ({ address, ownership, label }) => ({
        // this string doesnt matter as long as its the same source for all
        source: 'balance',
        target: address || label || '',
        value: ownership / totalOwnership,
      }),
    )
    if (otherRecipientsShare) {
      data.push({
        source: 'balance',
        target: '0x0',
        value: otherRecipientsShare / totalOwnership,
      })
    }

    const graph: { nodes: Node[]; links: SankeyDataItem[] } = {
      nodes: [],
      links: [],
    }
    const nodeIds: { [id: string]: boolean } = {}
    const idLinks: SankeyDataIDItem[] = []
    data.forEach((d) => {
      nodeIds[d.source] = true
      nodeIds[d.target] = true
      idLinks.push({
        source: d.source,
        target: d.target,
        value: +d.value,
      })
    })

    const nodeIdArray = Object.keys(nodeIds)
    idLinks.forEach((d, i) => {
      graph.links.push({
        source: nodeIdArray.indexOf(idLinks[i].source),
        target: nodeIdArray.indexOf(idLinks[i].target),
        value: idLinks[i].value,
      })
    })
    nodeIdArray.forEach((d) => {
      graph.nodes.push({ name: d })
    })

    const { nodes, links } = sankey({
      nodes: graph.nodes.map((d) => Object.assign({}, d)),
      links: graph.links.map((d) => Object.assign({}, d)),
    })
    const sourceNode = nodes.find((n: Node) => {
      return n.name === 'balance'
    })
    let shiftSourceY = 0
    let overrideSourceY = -1

    if (sourceNode && sourceNode.y0 && sourceNode.y1) {
      const sourceTotalHeight = sourceNode.y1 - sourceNode.y0
      const sourceCenter = sourceNode.y0 + sourceTotalHeight / 2
      shiftSourceY = 250 - sourceCenter
    }

    /** for the special case of 50/50 split, lets do something cool */
    if (
      recipients.length === 2 &&
      recipients[0].ownership === 500_000 &&
      recipients[1].ownership === 500_000
    ) {
      shiftSourceY = 0
      overrideSourceY = 250
    }

    // "nodes" are the rectangular bars

    // This is is code for the left-hand bar, which i'm
    // leaving out for aesthetic reasons.
    // svg
    //   .append('g')
    //   .selectAll('rect')
    //   .data(nodes.slice(0, 1))
    //   .join('rect')
    //   .attr('x', (d: SankeyNode) => d.x0)
    //   .attr('y', (d: SankeyNode) => {
    //     return d.name === 'source' ? d.y0 + shiftSourceY : d.y0
    //   })
    //   .attr('height', (d: SankeyNode) => (d.y1 - d.y0) / 2 + shiftSourceY)
    //   .attr('width', (d: SankeyNode) => d.x1 - d.x0)
    //   .style('fill', '#22C55E')

    svg
      .append('g')
      .selectAll('rect')
      .data(nodes.slice(1))
      .join('rect')
      .attr('x', (d: Node): number => d.x0 ?? 0)
      .attr('y', (d: Node): number => {
        return d.name === 'source' ? (d.y0 ?? 0) + shiftSourceY : (d.y0 ?? 0)
      })
      .attr('height', (d: Node): number =>
        Math.max(1, (d.y1 ?? 0) - (d.y0 ?? 0)),
      )
      .attr('width', (d: Node): number => (d.x1 ?? 0) - (d.x0 ?? 0))
      .style('fill', '#22C55E')

    // "links" are the bezier curves
    const link = svg
      .append('g')
      .attr('fill', 'none')
      .selectAll('g')
      .data(links)
      .join('g')
      .attr('stroke', 'none')
      .style('opacity', 0.7)

    link
      .append('path')
      .attr('d', (d): string =>
        sankeyLinkPath(d, shiftSourceY, overrideSourceY),
      )
      .attr('fill', 'url(#Gradient1)')

    if (animate) {
      const linkInner = svg
        .append('g')
        .attr('fill', 'none')
        .selectAll('g')
        .data(links)
        .join('g')
        .attr('stroke', '#22C55E')
        .style('opacity', 0.7)

      linkInner
        .append('path')
        .attr(
          'd',
          (
            d: SankeyLink<SankeyExtraProperties, SankeyExtraProperties>,
          ): string => sankeyLinkLine(d, shiftSourceY, overrideSourceY),
        )
        .attr('stroke-width', 2)
        .transition()
        .duration(400)
        .ease(d3.easeLinear)
        .attrTween('stroke-dasharray', function (this: SVGGeometryElement) {
          const length = this.getTotalLength()
          return d3.interpolate(`0,${length}`, `${length},${length}`)
        })
    }

    return () => {
      d3.select(svgEl).selectAll('g').remove()
    }
  }, [animate, otherRecipients, recipients])

  if (!recipients) {
    return <div />
  }
  return (
    <svg
      viewBox="0,0,500,500"
      height={'100%'}
      width={'100%'}
      ref={ref}
      preserveAspectRatio="none"
    >
      <defs>
        <linearGradient id="Gradient1" gradientTransform="rotate(5)">
          <stop stopColor="#4FE928" offset="0%" />
          <stop stopColor="#22C55E" offset="80%" />
          <stop stopColor="#06B245" offset="100%" />
        </linearGradient>
      </defs>
    </svg>
  )
}

export default SankeyChart
