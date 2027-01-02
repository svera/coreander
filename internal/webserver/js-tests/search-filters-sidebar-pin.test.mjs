import assert from 'node:assert/strict'
import { readFile } from 'node:fs/promises'
import test from 'node:test'
import vm from 'node:vm'

const source = await readFile(new URL('../embedded/js/search-filters-sidebar-pin.js', import.meta.url), 'utf8')

function setup() {
    const body = new EventTarget()
    const window = new EventTarget()
    const media = { matches: true }
    const classes = new Set()
    const sticky = {
        classList: {
            add: name => classes.add(name),
            remove: name => classes.delete(name),
            contains: name => classes.has(name),
        },
        style: {},
        scrollHeight: 400,
    }
    let columnBottom = 4300
    const column = {
        style: {},
        getBoundingClientRect: () => ({ top: 300 - body.scrollTop, bottom: columnBottom - body.scrollTop, left: 20, width: 300 }),
    }
    let headerTop = 200
    const header = { getBoundingClientRect: () => ({ top: headerTop - body.scrollTop }) }
    const document = {
        body,
        getElementById: id => id === 'search-filters-sidebar-col' ? column : null,
        querySelector: selector => {
            if (selector === '#search-filters-sidebar-col .search-filters-sidebar-sticky') return sticky
            if (selector.startsWith('#list-header,')) return header
            return null
        },
    }
    body.scrollTop = 0
    body.scrollTo = ({ top }) => {
        body.scrollTop = Math.max(0, top)
        body.dispatchEvent(new Event('scroll'))
    }
    window.matchMedia = () => media
    window.getComputedStyle = () => ({ display: 'block' })
    const frames = []
    vm.runInNewContext(source, {
        window, document,
        requestAnimationFrame: callback => frames.push(callback),
    })
    const flush = () => { while (frames.length) frames.shift()() }
    const swap = (target, scroll) => {
        const event = new Event('htmx:afterSwap')
        event.detail = {
            target: { id: target },
            requestConfig: { triggeringEvent: { detail: { coreanderScrollToResults: scroll } } },
        }
        body.dispatchEvent(event)
        flush()
    }
    return {
        body, window, media, sticky, column, flush, swap,
        setHeaderTop: top => { headerTop = top },
        setColumnBottom: bottom => { columnBottom = bottom },
        setStickyHeight: height => { sticky.scrollHeight = height },
    }
}

test('body scrolling pins and unpins the sidebar after a results swap', () => {
    const { body, sticky, column, flush, swap } = setup()
    body.scrollTop = 1000
    body.dispatchEvent(new Event('scroll'))
    flush()
    assert.equal(sticky.classList.contains('is-pinned'), true)
    swap('list', false)
    body.scrollTop = 0
    body.dispatchEvent(new Event('scroll'))
    flush()
    assert.equal(sticky.classList.contains('is-pinned'), false)
    assert.equal(column.style.minHeight, '')
    assert.equal(sticky.style.left, '')
})

test('pinned sidebar stays below the navbar without shrinking at the results bottom', () => {
    const { body, window, sticky, column, flush, setColumnBottom, setStickyHeight } = setup()
    setColumnBottom(1400)
    body.scrollTop = 500
    body.dispatchEvent(new Event('scroll'))
    flush()
    assert.equal(sticky.style.top, '96px')
    assert.equal(column.style.minHeight, 'min(400px, calc(100vh - 7rem))')
    assert.equal(sticky.style.maxHeight, undefined)

    body.scrollTop = 1100
    body.dispatchEvent(new Event('scroll'))
    flush()
    assert.equal(sticky.style.top, '96px')
    assert.equal(sticky.style.maxHeight, undefined)

    setStickyHeight(250)
    window.dispatchEvent(new Event('resize'))
    flush()
    assert.equal(column.style.minHeight, 'min(250px, calc(100vh - 7rem))')
    assert.equal(sticky.style.top, '96px')
    body.scrollTop = 1400
    body.dispatchEvent(new Event('scroll'))
    flush()
    assert.equal(sticky.style.top, '96px')
    assert.equal(sticky.style.maxHeight, undefined)
})

test('switching to mobile clears pinning', () => {
    const { body, window, media, sticky, column, flush } = setup()
    body.scrollTop = 1000
    body.dispatchEvent(new Event('scroll'))
    flush()
    media.matches = false
    window.dispatchEvent(new Event('resize'))
    flush()
    assert.equal(sticky.classList.contains('is-pinned'), false)
    assert.equal(column.style.minHeight, '')
})

test('only desktop filter-driven list swaps scroll to the current results header', () => {
    const { body, media, swap, setHeaderTop } = setup()
    body.scrollTop = 1000
    setHeaderTop(500)
    swap('other', true)
    assert.equal(body.scrollTop, 1000)
    swap('list', false)
    assert.equal(body.scrollTop, 1000)
    media.matches = false
    swap('list', true)
    assert.equal(body.scrollTop, 1000)
    media.matches = true
    swap('list', true)
    assert.equal(body.scrollTop, 404)
})
