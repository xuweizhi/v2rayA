import Vue from "vue";
import Input from "../../src/components/input/Input.vue";

export function mount(props, attrs) {
  const field = new Vue({
    data: { _isField: true, newType: "", props, changes: [] },
    render(h) {
      return h(Input, {
        attrs,
        props: this.props,
        on: { input: (value) => this.changes.push(value) },
      });
    },
  }).$mount();
  document.body.appendChild(field.$el);
  return field;
}
