import ModalRoutingRules from "./modalRoutingRules";

// Each modal owns its dismissal options. Buefy checks this array for both
// Escape and backdrop clicks, outside the editor's disabled fieldset.
export default function openRoutingRules(parent, connection = null) {
  const allowed = ["escape", "outside", "button"];
  const canCancel = [...allowed];
  return parent.$buefy.modal.open({
    parent,
    component: ModalRoutingRules,
    hasModalCard: true,
    props: { connection },
    canCancel,
    events: {
      busy(value) {
        canCancel.splice(0, canCancel.length, ...(value ? [] : allowed));
      },
    },
  });
}
