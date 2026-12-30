import assert from 'node:assert/strict'
import { readFile } from 'node:fs/promises'
import test from 'node:test'

const source = await readFile(new URL('../embedded/js/search-filter-utils.js', import.meta.url), 'utf8')
const { copyFormValues, initClearAllFilters, initClearRangeControls, initSizeFilter } = await import(`data:text/javascript;base64,${Buffer.from(source).toString('base64')}`)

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

test('size edits remove legacy constraints and switching units clears the bounds', () => {
    const makeControl = value => Object.assign(new EventTarget(), { value, tagName: 'INPUT' })
    const unit = makeControl('reading-time')
    const type = makeControl('')
    const bounds = [makeControl('1'), makeControl('3')]
    const legacy = [makeControl('1'), makeControl('3'), makeControl('100')]
    const help = [{ dataset: { sizeHelp: 'reading-time' } }, { dataset: { sizeHelp: 'pages' } }]
    const notice = { classList: { toggle: (_, hidden) => { notice.hidden = hidden } } }
    const filter = {
        querySelector: selector => ({ '.size-unit': unit, '.size-type': type, '.size-legacy-notice': notice })[selector],
        querySelectorAll: selector => ({ '.size-bound': bounds, '.size-legacy': legacy, '.size-help': help })[selector] || [],
    }
    initSizeFilter({ querySelector: () => filter })
    assert.equal(notice.hidden, false)
    assert.equal(bounds[0].max, '1000')
    assert.deepEqual(help.map(element => element.hidden), [false, true])

    bounds[0].value = '2'
    bounds[0].dispatchEvent(new Event('input'))
    assert.equal(type.value, 'reading-time')
    assert.deepEqual(legacy.map(input => input.value), ['', '', ''])
    assert.equal(notice.hidden, true)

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

test('clearing size removes hidden legacy ranges but keeps the selected unit', () => {
    const makeControl = (value, isUnit = false) => Object.assign(new EventTarget(), {
        value, tagName: isUnit ? 'SELECT' : 'INPUT', matches: selector => isUnit && selector === '.size-unit',
    })
    const bounds = [makeControl(''), makeControl('')]
    const unit = makeControl('pages', true)
    const type = makeControl('')
    const legacy = [makeControl('2')]
    const button = new EventTarget()
    const filter = {
        querySelector: selector => ({ '.size-unit': unit, '.size-type': type })[selector],
        querySelectorAll: selector => ({ '.size-bound': bounds, '.size-legacy': legacy })[selector] || [],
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
    assert.equal(legacy[0].value, '')
    assert.equal(unit.value, 'pages')
    assert.equal(button.disabled, true)
})

test('form synchronization copies the unit after the legacy values', () => {
    const sourceUnit = Object.assign(new EventTarget(), { value: 'pages' })
    const targetUnit = Object.assign(new EventTarget(), { value: 'reading-time' })
    const sourceInput = { name: 'pages-to', value: '100' }
    const targetInput = { name: 'pages-to', value: '' }
    const source = { elements: [sourceInput], querySelector: () => sourceUnit }
    const target = { elements: { 'pages-to': targetInput }, querySelector: () => targetUnit }
    let copiedValue
    targetUnit.addEventListener('size-sync', () => { copiedValue = targetInput.value })
    copyFormValues(source, target)
    assert.equal(targetUnit.value, 'pages')
    assert.equal(copiedValue, '100')
})

test('clear all removes hidden legacy ranges before refreshing range controls', () => {
    const oldDocument = globalThis.document
    const oldObserver = globalThis.MutationObserver
    globalThis.document = { getElementById: () => null }
    globalThis.MutationObserver = class { observe() {} }
    try {
        const legacy = { value: '100', tagName: 'INPUT' }
        const type = { value: '', tagName: 'INPUT' }
        const button = new EventTarget()
        const panel = new EventTarget()
        panel.querySelector = selector => selector === '.clear-all-filters' ? button : null
        panel.querySelectorAll = selector => {
            if (selector === '.size-legacy') return [legacy]
            if (selector === '.size-legacy, .size-type') return [legacy, type]
            return []
        }
        panel.contains = () => false
        const form = new EventTarget()
        form.querySelectorAll = () => []
        let refreshed = false
        initClearAllFilters(panel, form, {
            resetRangeControls: () => {
                assert.equal(legacy.value, '')
                refreshed = true
            },
        })
        assert.equal(button.disabled, false)
        button.dispatchEvent(new Event('click', { cancelable: true }))
        assert.equal(refreshed, true)
        assert.equal(button.disabled, true)
    } finally {
        globalThis.document = oldDocument
        globalThis.MutationObserver = oldObserver
    }
})
