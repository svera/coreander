import assert from 'node:assert/strict'
import { readFile } from 'node:fs/promises'
import test from 'node:test'

const source = await readFile(new URL('../embedded/js/search-filter-utils.js', import.meta.url), 'utf8')
const { copyFormValues, initClearAllFilters, initClearRangeControls, initFilterFormBehavior, initSizeFilter } = await import(`data:text/javascript;base64,${Buffer.from(source).toString('base64')}`)

test('filter updates mark results for scrolling but sort and tab updates do not', () => {
    const originals = {
        document: globalThis.document,
        window: globalThis.window,
        history: globalThis.history,
        FormData: globalThis.FormData,
    }
    const form = Object.assign(new EventTarget(), {
        dataset: {},
        getAttribute: () => '/search',
    })
    const body = new EventTarget()
    const updates = []
    globalThis.document = { body, getElementById: id => id === 'search-filters-form' ? form : null }
    globalThis.window = { htmx: { trigger: (...args) => updates.push(args) } }
    globalThis.history = { replaceState() {} }
    globalThis.FormData = class { *entries() { yield ['extension', 'epub'] } }
    try {
        initFilterFormBehavior({
            searchFilters: {},
            searchFiltersForm: form,
            composeDateControls() {},
            syncOffcanvas() {},
        })
        form.dispatchEvent(new Event('submit', { cancelable: true }))
        form._coreanderApplyFilters(false)
        assert.deepEqual(updates.map(([, event, detail]) => [event, detail.coreanderScrollToResults]), [
            ['update', true],
            ['update', false],
        ])
    } finally {
        Object.assign(globalThis, originals)
    }
})

for (const tag of ['input', 'select']) {
    test(`range clear controls track and reset ${tag} values`, () => {
        const controls = [new EventTarget(), new EventTarget()]
        controls.forEach(control => {
            control.value = ''
            control.tagName = tag.toUpperCase()
        })
        const button = new EventTarget()
        const group = {
            querySelectorAll: selector => selector.split(', ').includes(tag) ? controls : [],
            querySelector: selector => selector === '.clear-range-control'
                ? button
                : selector.split(', ').includes(tag) ? controls[0] : null,
        }
        button.closest = () => group
        const filters = new EventTarget()
        filters.querySelectorAll = selector => selector === '.clear-range-control' ? [button] : []
        controls.forEach(control => {
            for (const type of ['input', 'change']) {
                control.addEventListener(type, () => filters.dispatchEvent(new Event(type)))
            }
        })
        const reset = initClearRangeControls(filters)
        assert.equal(button.disabled, true)

        controls[1].value = '0'
        controls[1].dispatchEvent(new Event('change'))
        assert.equal(button.disabled, tag !== 'select')
        if (tag === 'select') {
            button.dispatchEvent(new Event('click', { cancelable: true }))
            assert.deepEqual(controls.map(control => control.value), ['', ''])
            assert.equal(button.disabled, true)
        }

        controls[1].value = '5'
        controls[1].dispatchEvent(new Event('change'))
        assert.equal(button.disabled, false)

        let inputEvents = 0
        controls[0].addEventListener('input', () => { inputEvents++ })
        button.dispatchEvent(new Event('click', { cancelable: true }))
        assert.deepEqual(controls.map(control => control.value), ['', ''])
        assert.equal(button.disabled, true)
        assert.equal(inputEvents, 1)

        controls[0].value = '1'
        controls[0].dispatchEvent(new Event('input'))
        assert.equal(button.disabled, false)
        reset()
        assert.deepEqual(controls.map(control => control.value), ['', ''])
        assert.equal(button.disabled, true)
    })
}

test('score range clear button refreshes after form values are synchronized', () => {
    const controls = [
        { value: '', tagName: 'SELECT' },
        { value: '', tagName: 'SELECT' },
    ]
    const button = new EventTarget()
    const group = {
        querySelectorAll: () => controls,
        querySelector: () => button,
    }
    button.closest = () => group
    const filters = new EventTarget()
    filters.querySelectorAll = () => [button]
    initClearRangeControls(filters)
    assert.equal(button.disabled, true)

    for (const value of ['0', '3', '5', '']) {
        controls[1].value = value
        filters.dispatchEvent(new Event('input'))
        assert.equal(button.disabled, value === '')
    }
})

test('switching size units clears the bounds and updates the help', () => {
    const makeControl = value => Object.assign(new EventTarget(), { value, tagName: 'INPUT' })
    const unit = makeControl('reading-time')
    const type = makeControl('')
    const bounds = [makeControl('1'), makeControl('3')]
    const help = [{ dataset: { sizeHelp: 'reading-time' } }, { dataset: { sizeHelp: 'pages' } }]
    const filter = {
        querySelector: selector => ({ '.size-unit': unit, '.size-type': type })[selector],
        querySelectorAll: selector => ({ '.size-bound': bounds, '.size-help': help })[selector] || [],
    }
    initSizeFilter({ querySelector: () => filter })
    assert.equal(bounds[0].max, '1000')
    assert.deepEqual(help.map(element => element.hidden), [false, true])

    bounds[0].value = '2'
    bounds[0].dispatchEvent(new Event('input'))
    assert.equal(type.value, 'reading-time')

    unit.value = 'pages'
    unit.dispatchEvent(new Event('change'))
    assert.deepEqual(bounds.map(input => input.value), ['', ''])
    assert.equal(type.value, '')
    assert.equal(bounds[0].max, '10000')
    assert.deepEqual(help.map(element => element.hidden), [true, false])
    bounds[1].value = '100'
    bounds[1].dispatchEvent(new Event('input'))
    assert.equal(type.value, 'pages')
    bounds[1].value = ''
    bounds[1].dispatchEvent(new Event('input'))
    assert.equal(type.value, '')
    unit.value = 'reading-time'
    unit.dispatchEvent(new Event('size-sync'))
    assert.deepEqual(help.map(element => element.hidden), [false, true])
})

test('clearing size removes the range but keeps the selected unit', () => {
    const makeControl = (value, isUnit = false) => Object.assign(new EventTarget(), {
        value, tagName: isUnit ? 'SELECT' : 'INPUT', matches: selector => isUnit && selector === '.size-unit',
    })
    const bounds = [makeControl('2'), makeControl('')]
    const unit = makeControl('pages', true)
    const type = makeControl('pages')
    const button = new EventTarget()
    const filter = {
        querySelector: selector => ({ '.size-unit': unit, '.size-type': type })[selector],
        querySelectorAll: selector => selector === '.size-bound' ? bounds : [],
    }
    const group = {
        closest: () => filter,
        querySelector: selector => selector === '.clear-range-control' ? button : bounds[0],
        querySelectorAll: () => [...bounds, unit],
    }
    button.closest = () => group
    const panel = new EventTarget()
    panel.querySelector = () => filter
    panel.querySelectorAll = () => [button]
    initSizeFilter(panel)
    bounds[0].addEventListener('input', () => panel.dispatchEvent(new Event('input')))
    initClearRangeControls(panel)
    assert.equal(button.disabled, false)
    button.dispatchEvent(new Event('click', { cancelable: true }))
    assert.equal(bounds[0].value, '')
    assert.equal(type.value, '')
    assert.equal(unit.value, 'pages')
    assert.equal(button.disabled, true)
})

test('form synchronization copies size values and updates unit guidance', () => {
    const sourceUnit = Object.assign(new EventTarget(), { value: 'pages' })
    const targetUnit = Object.assign(new EventTarget(), { value: 'reading-time' })
    const sourceInput = { name: 'size-to', value: '100' }
    const targetInput = { name: 'size-to', value: '' }
    const help = [{ dataset: { sizeHelp: 'reading-time' } }, { dataset: { sizeHelp: 'pages' } }]
    const filter = {
        querySelector: selector => ({ '.size-unit': targetUnit, '.size-type': { value: '' } })[selector],
        querySelectorAll: selector => selector === '.size-help' ? help : [],
    }
    initSizeFilter({ querySelector: () => filter })
    const source = { elements: [sourceInput], querySelector: () => sourceUnit }
    const target = { elements: { 'size-to': targetInput }, querySelector: () => targetUnit }
    copyFormValues(source, target)
    assert.equal(targetUnit.value, 'pages')
    assert.equal(targetInput.value, '100')
    assert.deepEqual(help.map(element => element.hidden), [true, false])
})

test('clear all removes the size filter', () => {
    const oldDocument = globalThis.document
    const oldObserver = globalThis.MutationObserver
    globalThis.document = { getElementById: () => null }
    globalThis.MutationObserver = class { observe() {} }
    try {
        const type = { value: 'pages', tagName: 'INPUT' }
        const bound = { value: '100', tagName: 'INPUT', closest: () => null }
        const button = new EventTarget()
        const panel = new EventTarget()
        panel.querySelector = selector => selector === '.clear-all-filters' ? button : null
        panel.querySelectorAll = selector => {
            if (selector === 'input[type="search"], input[type="text"], input[type="number"]') return [bound]
            if (selector === '.size-type') return [type]
            return []
        }
        panel.contains = () => false
        const form = new EventTarget()
        form.querySelectorAll = () => []
        initClearAllFilters(panel, form, {
            resetRangeControls: () => { bound.value = '' },
        })
        assert.equal(button.disabled, false)
        button.dispatchEvent(new Event('click', { cancelable: true }))
        assert.equal(type.value, '')
        assert.equal(bound.value, '')
        assert.equal(button.disabled, true)
    } finally {
        globalThis.document = oldDocument
        globalThis.MutationObserver = oldObserver
    }
})
