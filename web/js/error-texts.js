// What the API's error codes say, in Spanish. The API's own messages are in English (they are for
// whoever reads the logs or calls the API), so `apiFetch` replaces them with these when it knows the
// code; for one it does not know, the API's message is shown as it is. A page that wants to say
// something more specific for a code (distribution-common.js's apiErrorText, account-tree.js's
// accountingErrorText) still can: it reads `err.code`.
//
// A text is a string, or a function of the API's message for the codes whose message carries
// something worth showing (the names of the accounts missing, the totals that do not match).

// What follows the first ": " of the API's message, if anything (names, ids...).
const detailOf = (message) => {
  const i = (message ?? '').indexOf(': ');
  return i === -1 ? '' : message.slice(i + 2);
};
const withDetail = (text) => (message) => {
  const detail = detailOf(message);
  return detail ? `${text} (${detail})` : text;
};

const texts = {
  // General
  internal_error: 'Ha ocurrido un error inesperado en el servidor. Inténtalo de nuevo más tarde.',
  rate_limited: 'Demasiadas peticiones desde esta dirección. Espera un poco e inténtalo de nuevo.',
  unauthorized: 'Tu sesión no es válida o ha caducado. Vuelve a entrar.',
  forbidden: 'No tienes permiso para hacer esto.',
  not_found: 'No se ha encontrado lo que buscabas.',
  invalid_body: 'Los datos enviados no son válidos.',
  invalid_id: 'El identificador no es válido.',
  invalid_date: 'La fecha no es válida.',
  invalid_kind: 'El tipo de evento no es válido.',
  invalid_date_range: 'La fecha de fin no puede ser anterior a la de inicio.',
  invalid_item_code:
    'El código no puede ser solo números: añádele alguna letra o un guion (por ejemplo, C-12).',
  duplicate_activity: 'Ya hay una actividad con ese título que empieza ese día.',
  invalid_type: 'El tipo no es válido.',
  invalid_name: 'Hace falta un nombre válido.',
  invalid_status: 'El estado no es válido.',
  invalid_year: 'El año tiene que estar entre 1900 y 2200.',
  invalid_limit: 'El número de resultados por página no es válido.',
  invalid_offset: 'La posición de la página no es válida.',
  invalid_order: 'El orden no es válido.',
  invalid_sort: 'La columna de ordenación no es válida.',
  invalid_direction: 'La dirección del movimiento no es válida.',
  missing_fields: 'Faltan datos obligatorios.',
  duplicate: 'Ya existe otro registro con esos datos: no se pueden repetir.',
  reorder_mismatch:
    'La lista ha cambiado mientras la ordenabas. Recarga la página e inténtalo de nuevo.',
  file_required: 'Elige un fichero que no esté vacío.',
  file_too_large: 'El fichero es demasiado grande.',
  invalid_path: 'Esa ruta no es válida.',
  not_a_directory: 'Eso es un fichero, no una carpeta.',
  not_a_file: 'Eso es una carpeta, no un fichero.',

  // Sign-in and sessions
  invalid_token: 'El enlace de acceso no es válido o ha caducado. Pide uno nuevo.',
  invalid_code: 'El código no es válido o ha caducado.',
  unknown_details: 'No hay ninguna persona con ese correo y ese teléfono que tenga acceso.',
  no_access:
    'No tienes acceso a la Intranet: solo pueden entrar los socios actuales. Si crees que es un error, ponte en contacto con la Junta Directiva.',
  not_impersonating: 'Esta sesión no es una impersonación.',
  cannot_impersonate_self: 'No puedes impersonarte a ti mismo.',
  not_eligible: 'Esa persona no puede usar la intranet, así que no se puede entrar como ella.',
  impersonating: 'Una sesión impersonada no puede cambiar de roles.',
  invalid_roles: 'Elige al menos un rol.',
  unknown_role: 'Alguno de los roles no existe.',
  no_baseline_role:
    'Hace falta al menos Administrador, Junta o Socio: sin ninguno no se puede usar nada.',

  // People, roles, membership
  invalid_login: 'El login solo puede llevar letras minúsculas, números, puntos y guiones.',
  has_references:
    'No se puede borrar: la persona todavía tiene datos asociados (roles, periodos de socio, licencias, actividades, cuotas…). Quítaselos antes.',
  cannot_delete_self: 'No puedes borrar tu propia cuenta.',
  restricted_fields:
    'Solo puedes cambiar tus datos de contacto; el resto lo cambia un administrador.',
  automatic_role: 'Ese rol es automático: no se concede ni se quita a mano.',
  system_role: 'Ese rol es del sistema y no se puede borrar.',
  role_in_use: 'Ese rol lo tiene alguien todavía: quítaselo antes de borrarlo.',
  last_admin: 'No se puede quitar el rol de administrador al único administrador que queda.',
  self_admin_removal: 'Un administrador no puede quitarse a sí mismo el rol de administrador.',
  overlapping_period: 'Ese periodo se solapa con otro que ya existe para esta persona.',
  on_leave:
    'Está de baja temporal todo ese año: el club no le tramita una licencia, solo se pueden anotar las que no tramita el club.',
  position_taken:
    'Ese cargo ya lo tiene otra persona en esas fechas: solo puede haber un presidente, un secretario y un tesorero a la vez.',
  outside_membership_period:
    'La baja temporal tiene que caer dentro de un periodo en el que la persona fue socia.',
  start_date_required:
    'Hace falta la fecha de inicio, porque la persona aún no tiene ningún periodo de socio.',
  due_already_recorded: 'Esa cuota ya está registrada para esa persona y ese año.',
  unknown_transaction: 'La transacción indicada no existe.',
  transaction_not_for_dues:
    'La transacción no tiene ningún apunte en una cuenta que admita cuotas anuales.',
  transaction_not_for_licenses:
    'La transacción no tiene ningún apunte en una cuenta que admita licencias.',
  invalid_position: 'El cargo no es válido.',
  invalid_license_type: 'El tipo de licencia no es válido.',
  license_in_year:
    'La persona ya tiene una licencia ese año: lo que se puede pedir es una ampliación de ella.',
  invalid_extension: 'La licencia que se quiere ampliar tiene que ser de la misma persona y año.',
  extended_not_processed: 'La licencia que se quiere ampliar todavía no está tramitada.',
  already_extended: 'Esa licencia ya se ha ampliado.',
  not_an_extension: 'Ese tipo de licencia no se puede pedir como ampliación del actual.',
  price_not_allowed: 'Solo se puede poner precio a un tipo de licencia que tramita el club.',
  no_price_for_year: 'El club no tiene fijado el precio de ese tipo de licencia para ese año.',
  age_out_of_range: 'La edad de la persona ese año no está dentro del rango del tipo de licencia.',
  invalid_age_range: 'La edad mínima no puede ser negativa ni mayor que la máxima.',
  extension_not_dearer:
    'Una licencia a la que se puede ampliar tiene que costar más que aquella de la que viene.',
  self_extension: 'Un tipo de licencia no puede ser ampliación de sí mismo.',
  delivered_not_processed: 'Una licencia no se puede entregar antes de tramitarla.',
  license_already_paid: 'Esta licencia ya está pagada: quita antes el pago.',
  due_not_paid:
    'La persona no ha pagado la cuota de ese año: apunta antes su cuota para poder pagar una licencia del club.',
  payment_required:
    'Una licencia del club se guarda pagada: indica la cuenta en la que se ingresa.',
  license_not_deliverable: 'El club no tramita este tipo de licencia: no tiene fecha de entrega.',
  license_not_paid: 'La licencia no se puede tramitar hasta que esté pagada.',
  no_license_account:
    'No hay ninguna cuenta de ingresos marcada para licencias (se marca al editar la cuenta, en Contabilidad).',
  income_account_required:
    'Hay varias cuentas de ingresos que lo admiten: indica en cuál se ingresa.',
  invalid_fee: 'La cuota no puede ser negativa.',
  overlapping_ages: 'Las edades de esta franja se solapan con las de otra.',
  no_fee_for_age: 'Ninguna franja de edad cubre a esta persona: indica el importe de la cuota.',
  no_dues_account:
    'No hay ninguna cuenta de ingresos marcada para cuotas (se marca al editar la cuenta, en Contabilidad).',
  not_a_dues_account: 'La cuenta de ingresos elegida no admite cuotas.',
  not_a_license_account: 'La cuenta de ingresos elegida no admite licencias.',
  nothing_to_pay: 'Esta licencia no tiene precio: el club no la ha cobrado.',
  license_has_extension: 'Esta licencia tiene una ampliación: bórrala antes.',
  invalid_pending: 'El filtro de pendientes no es válido.',
  invalid_other_detail: 'Una licencia «Otra» necesita que digas cuál es, y las demás no.',
  not_active_member:
    'La persona tiene que haber sido socia en algún momento del año de la licencia.',

  // Activities
  invalid_visibility: 'La visibilidad no es válida.',
  duplicate_holiday: 'Ya hay un festivo en esa fecha.',
  not_a_member:
    'Solo un socio puede apuntarse a una actividad (y quien la apunta tiene que serlo).',
  unknown_participant: 'Alguno de los participantes no existe.',
  title_required: 'Hace falta un título.',
  description_required: 'Un recurso de texto necesita una descripción.',
  description_not_allowed: 'Solo un recurso de texto puede tener descripción.',
  invalid_fields: 'Los datos no corresponden al tipo de recurso.',
  invalid_activity_id: 'La actividad indicada no es válida.',

  // Material
  duplicate_item_code: 'Ya hay otro material con ese código.',
  invalid_item_fields: 'Los datos no corresponden al tipo de material elegido.',
  model_without_brand: 'Un modelo solo se puede indicar si hay marca.',
  single_unit_item: 'Las cuerdas y las sacas son siempre una sola unidad.',
  invalid_days: 'El número de días tiene que estar entre 1 y 730.',
  archive_unavailable:
    'El archivo no está disponible ahora mismo. Avisa a quien administra la intranet.',
  // Lugares
  place_area_required: 'Elige dónde está el lugar.',
  unknown_area: 'Esa zona no existe.',
  area_root_admin_only:
    'Solo un administrador puede añadir un país, una zona que no está dentro de otra.',
  area_spain_admin_only:
    'Las zonas de España se cargan automáticamente: solo un administrador puede añadir una a mano.',
  area_move_cycle: 'Una zona no se puede mover dentro de sí misma ni de una zona que tiene dentro.',
  area_name_required: 'Escribe el nombre de la zona.',
  area_kind_required:
    'Di qué tipo de zona es (Provincia, Distrito, Parroquia…): todavía no hay ninguna dentro de esa.',
  area_text_too_long: 'El nombre o el tipo de la zona es demasiado largo.',
  area_merge_self: 'Una zona no se puede fusionar consigo misma.',
  duplicate_area: 'Ya hay una zona con ese nombre dentro de esa.',
  area_has_children: 'Esta zona tiene otras zonas dentro y no se puede borrar.',
  area_in_use: 'Esta zona tiene lugares y no se puede borrar.',
  area_merge_parents: 'Solo se pueden fusionar dos zonas que estén dentro de la misma.',
  unknown_place_type: 'Ese tipo de lugar no existe.',
  place_type_required: 'Elige el tipo de lugar.',
  place_name_required: 'Escribe el nombre del lugar.',
  concurrent_update: 'Otra persona ha cambiado el lugar a la vez. Vuelve a intentarlo.',
  invalid_place_state: 'El estado del lugar no es válido.',
  invalid_coordinates:
    'Las coordenadas no son válidas: latitud entre -90 y 90, longitud entre -180 y 180.',
  unknown_place: 'Ese lugar no existe.',
  place_not_in_activity: 'Ese lugar no es uno de los lugares de la actividad.',
  place_in_memoria:
    'Hay elementos de la memoria sobre ese lugar: cámbialos o quítalos antes de quitar el lugar.',
  too_many_places: 'Una actividad no puede ir a tantos lugares.',
  place_has_activities:
    'Este lugar tiene actividades y no se puede borrar: se conserva lo que se ha hecho en él.',
  place_in_use:
    'Este lugar se usa (por ejemplo, en actividades del club) y no se puede borrar: se conserva lo que se ha hecho en él.',
  catalogue_unavailable:
    'El catálogo de lugares no responde ahora mismo. Inténtalo de nuevo en unos minutos.',
  invalid_place_visibility:
    'La visibilidad no es válida: cada nivel es «solo el club» o «público».',
  visibility_too_open:
    'La localización y el contenido no pueden estar más abiertos que el lugar: quien no puede ver el lugar no sabe que existe.',
  place_protected: 'Un lugar protegido no puede tener nada público.',
  invalid_radius: 'El radio de búsqueda no es válido: de 1 a 2000 metros.',
  place_not_linked: 'Este lugar no está vinculado con ningún elemento de OpenStreetMap.',
  unknown_osm_element: 'Ese elemento de OpenStreetMap no está en la copia del club.',
  osm_element_in_use: 'Ya hay un lugar que es ese elemento de OpenStreetMap.',
  invalid_bbox: 'El área del mapa no es válida.',
  invalid_osm_query: 'El texto que buscas es demasiado largo (200 caracteres como máximo).',
  invalid_osm_category: 'La categoría de OpenStreetMap no es válida.',
  invalid_osm_element: 'El tipo de elemento de OpenStreetMap no es válido.',
  search_unavailable: 'Ahora no se puede buscar sitios: prueba de nuevo en un rato.',
  locate_unavailable: 'Ahora no se puede consultar la zona de unas coordenadas.',
  invalid_altitude: 'La altitud no es válida: entre -500 y 9000 metros sobre el nivel del mar.',
  invalid_place_measure: 'La profundidad o el desarrollo del lugar no son válidos.',
  invalid_place_fields:
    'El subtipo, la profundidad, el desarrollo y la geología son solo de las cavidades; la ficha técnica, de las cavidades y los cañones; y el estado, de los tipos que lo tienen.',
  system_name_required: 'Escribe el nombre del sistema.',
  system_name_too_long: 'El nombre del sistema es demasiado largo (200 caracteres como máximo).',
  duplicate_system: 'Ya hay un sistema con ese nombre.',
  unknown_system: 'Ese sistema no existe.',
  not_a_cavity: 'Solo una cavidad puede estar en un sistema.',
  place_subtype_required: 'Elige qué es la cavidad: cueva, sima, torca, mina, abrigo…',
  unknown_subtype: 'Ese subtipo no existe.',
  subtype_name_required: 'Escribe el nombre del subtipo.',
  duplicate_subtype: 'Ya hay un subtipo con ese nombre.',
  subtype_in_use: 'Ese subtipo tiene lugares y no se puede borrar.',
  invalid_alt_names: 'Los otros nombres son 20 como máximo, de 200 caracteres cada uno.',
  unknown_geology: 'Esa geología no existe.',
  geology_name_required: 'Escribe el nombre de la geología.',
  duplicate_geology: 'Ya hay una geología con ese nombre.',
  geology_in_use: 'Esta geología tiene lugares y no se puede borrar.',
  invalid_point_kind: 'Elige qué es el punto.',
  place_type_name_required: 'Escribe el nombre del tipo.',
  duplicate_place_type: 'Ya hay un tipo de lugar con ese nombre.',
  place_type_in_use: 'Este tipo tiene lugares y no se puede borrar.',
  fixed_place_type: 'Los tipos Cueva, Sima y Cañón son fijos: no se pueden renombrar ni borrar.',
  // Biblioteca
  invalid_item_year: 'El año del ejemplar tiene que estar entre 1000 y 2200.',
  type_required: 'Elige el tipo del ejemplar.',
  unknown_library_type: 'Ese tipo de ejemplar no existe.',
  type_name_required: 'Escribe el nombre del tipo.',
  type_name_too_long: 'El nombre del tipo es demasiado largo (60 caracteres como máximo).',
  duplicate_library_type: 'Ya hay un tipo con ese nombre.',
  library_type_in_use: 'Este tipo tiene ejemplares y no se puede borrar.',
  acquired_on_required: 'Indica cuándo se adquirió el ejemplar.',
  invalid_end_reason: 'El motivo de la baja tiene que ser pérdida, retirada o venta.',
  end_incomplete: 'La fecha y el motivo de la baja van juntos: pon los dos o ninguno.',
  invalid_item_dates:
    'Las fechas del ejemplar no son válidas: ni en el futuro, ni la baja antes de la adquisición, ni de acuerdo con sus préstamos.',
  item_ended: 'El ejemplar ya no está en la biblioteca y no se puede prestar.',
  item_on_loan: 'El ejemplar está prestado: apunta primero su devolución.',
  comment_required: 'Escribe el comentario.',
  comment_too_long: 'El comentario es demasiado largo (2000 caracteres como máximo).',
  cover_not_image: 'La portada tiene que ser una imagen.',
  file_title_too_long: 'El título del fichero es demasiado largo (200 caracteres como máximo).',
  invalid_dates:
    'Las fechas del préstamo no son válidas: ni en el futuro, ni una devolución anterior al préstamo.',
  not_yours: 'Solo quien lo añadió, o quien gestiona la biblioteca, puede quitarlo.',
  place_file_not_yours: 'Solo quien lo añadió o la Junta puede quitar este fichero.',
  item_has_loans:
    'Este ejemplar se ha prestado alguna vez y no se puede borrar: se conserva su historial.',
  item_not_available: 'El ejemplar no está disponible: está prestado.',
  loan_already_returned: 'Este préstamo ya está devuelto.',
  loan_recipient_not_member: 'Un ejemplar solo se puede prestar a un socio.',
  loan_login_required: 'Elige a qué socio se presta el ejemplar.',
  duplicate_material:
    'Ya hay otro material exactamente igual (mismo tipo, marca, modelo, código, descripción y atributos). Si tienes más unidades, súmalas a ese material.',
  color_too_long: 'El color es demasiado largo (40 caracteres como máximo).',
  item_description_required: 'La descripción es obligatoria para este tipo de material.',
  missing_attribute: 'Falta un atributo obligatorio del tipo de material.',
  invalid_attribute: 'Alguno de los atributos no corresponde al tipo de material elegido.',
  duplicate_attribute: 'Ese tipo ya tiene un atributo con ese nombre.',
  duplicate_option: 'Ese atributo ya tiene una opción con ese nombre.',
  option_in_use: 'Hay material con esa opción: no se puede quitar.',
  would_duplicate_items:
    'Con este cambio habría dos materiales exactamente iguales del mismo tipo: distínguelos antes.',
  duplicate_type: 'Ya hay otro tipo de material con ese nombre.',
  type_in_use: 'El tipo tiene material y no se puede borrar.',
  fixed_type: 'Los tipos «Cuerda» y «Saca» son fijos: no se pueden renombrar ni borrar.',
  item_has_movements:
    'Este material tiene movimientos (préstamos, ventas, pérdidas…) y no se puede borrar.',
  movement_needed:
    'No se puede borrar este movimiento: otros movimientos dependen de él (se quedaría el stock en negativo o una devolución sin préstamo).',
  activity_in_use:
    'La actividad todavía tiene participantes, recursos o movimientos de material: quítalos antes de borrarla.',
  has_guests: 'Esa persona tiene invitados en la actividad: quítalos antes.',
  duplicate_guest: 'Esa persona ya ha apuntado a un invitado con ese nombre.',
  inviter_not_signed_up: 'Quien invita tiene que estar apuntado a la actividad.',
  invited_by_required: 'Hay que indicar cuál de los apuntados invita.',
  activity_full: 'La actividad está completa: no se puede apuntar a nadie más.',
  max_below_attendance:
    'El máximo no puede ser menor que las personas que ya van (socios e invitados).',
  invalid_max_participants: 'El máximo de apuntados tiene que ser un número de 1 o más.',
  kind_change:
    'Una cuerda o una saca no puede cambiar de tipo, ni el material general pasar a ser cuerda o saca.',
  unknown_type: 'El tipo de material no existe.',
  insufficient_stock: 'No queda cantidad suficiente disponible.',
  activity_required: 'Los préstamos y las devoluciones tienen que ir asociados a una actividad.',
  login_required: 'Los alquileres necesitan indicar a qué persona se hacen.',
  not_loanable: 'Este material no se puede prestar.',
  not_rentable: 'Este material no se puede alquilar (no tiene precio de alquiler).',
  not_sellable: 'Este material no se puede vender (no tiene precio de venta).',
  return_exceeds_loaned: 'No se puede devolver más de lo que hay prestado para esta actividad.',
  recipient_not_member: 'Un préstamo o un alquiler solo puede ser para un socio.',
  recipient_not_member_or_former: 'Una venta solo puede ser para un socio o un antiguo socio.',
  recipient_not_allowed: 'Las altas, pérdidas, abandonos y retiradas no tienen destinatario.',

  // Accounting
  account_has_children:
    'Una cuenta que agrupa otras cuentas no puede tener transacciones: usa una de sus cuentas hijas.',
  parent_has_entries:
    'Una cuenta que ya tiene transacciones no puede tener cuentas hijas: elige otra cuenta superior.',
  account_in_use:
    'La cuenta se sigue usando (tiene cuentas hijas o transacciones): no se puede borrar.',
  circular_parent: 'Una cuenta no puede colgar de ella misma ni de una de sus descendientes.',
  duplicate_code: 'Otra cuenta ya tiene ese código.',
  duplicate_account: 'Una cuenta solo puede aparecer una vez.',
  unknown_account: 'Alguna de las cuentas no existe.',
  unknown_parent_account: 'La cuenta superior no existe.',
  invalid_amount: 'Los importes no pueden ser cero.',
  too_few_entries: 'Una transacción necesita al menos dos apuntes.',
  unbalanced: (message) => {
    const m = /income ([\d.,-]+), expenses ([\d.,-]+)/.exec(message ?? '');
    return m
      ? `Los ingresos (${m[1]} €) y los gastos (${m[2]} €) tienen que sumar lo mismo.`
      : 'Los ingresos y los gastos tienen que sumar lo mismo.';
  },
  not_income_for_dues_licenses:
    'Una cuenta para cuotas anuales o licencias tiene que ser de tipo «ingresos».',
  not_income_for_distributions:
    'La cuenta de los pagos de un reparto tiene que ser de tipo «ingresos».',
  not_income_for_material:
    'La cuenta de los alquileres o las ventas de material tiene que ser de tipo «ingresos».',
  no_material_account:
    'No hay ninguna cuenta marcada para los alquileres o las ventas de material (se marca en Contabilidad).',
  transaction_has_material_movement:
    'Esta transacción la registró una venta o un alquiler de material: borra el movimiento en /material y se borrará con él.',
  transaction_has_licenses:
    'Esta transacción es el pago de una o más licencias, así que no se puede borrar.',
  transaction_has_distribution_payments:
    'Esta transacción es el pago de un reparto y ya no se puede deshacer porque los pedidos han cambiado: quita el pago en el reparto.',
  transaction_has_files: 'Esta transacción tiene ficheros adjuntos: quítalos primero.',
  transaction_not_found: 'La transacción no existe.',

  // Budgets
  invalid_item:
    'Cada partida necesita un nombre y un importe de cero o más, con como mucho dos decimales.',
  duplicate_item: withDetail('Hay dos partidas con el mismo nombre en la misma parte'),
  item_without_accounts: withDetail('Cada partida necesita al menos una cuenta'),
  account_not_budgetable: withDetail(
    'Solo las cuentas que tienen transacciones (no las que agrupan otras) pueden estar en un presupuesto',
  ),
  account_type_mismatch: withDetail(
    'El tipo de una cuenta tiene que coincidir con el de la parte donde está la partida',
  ),
  accounts_missing: (message) => {
    const detail = detailOf(message);
    return detail
      ? `Faltan cuentas por incluir en el presupuesto: ${detail}.`
      : 'Faltan cuentas por incluir en el presupuesto.';
  },

  // Club data
  invalid_label: 'Hace falta una etiqueta de hasta 100 caracteres.',
  invalid_value: 'Hace falta un valor de hasta 500 caracteres.',
  invalid_copy:
    'El texto a copiar no puede pasar de 500 caracteres, y el nombre del botón (hasta 100) necesita un texto a copiar.',

  // Distributions
  cutoff_required: 'Un reparto para todos los socios necesita una fecha de corte.',
  invalid_audience: 'El destinatario del reparto no es válido.',
  invalid_price: 'Los precios no pueden ser negativos.',
  invalid_max_extra: 'El máximo de extras necesita un precio de extra y no puede ser negativo.',
  invalid_options:
    'Cada opción necesita un nombre y al menos un valor, y los nombres y los valores no se pueden repetir.',
  invalid_articles:
    'Cada artículo necesita un nombre distinto, un precio de 0 o más y, si tiene límite, uno de al menos 1.',
  articles_conflict:
    'Un reparto con artículos es para quien se apunte y no tiene opciones, extras ni precio propio.',
  invalid_numbering:
    'Cada campo de numeración necesita un nombre distinto y valores como «124-133, 137», con como mucho 100000 en total.',
  invalid_status_transition: 'El estado del reparto solo puede avanzar un paso cada vez.',
  article_required: 'Di qué artículo pides.',
  unknown_article: 'El artículo no existe.',
  invalid_quantity:
    'La cantidad solo vale para unidades de un artículo, y tiene que estar entre 1 y 100000.',
  not_open: 'Este reparto no está abierto para elegir.',
  invalid_choices: 'Hay que elegir exactamente uno de los valores de cada opción.',
  unit_locked: 'Este pedido ya se ha recogido o pagado y no se puede cambiar.',
  unit_paid: 'Este pedido tiene pagos: quítalos primero.',
  not_deliverable: 'Hasta que el reparto deje de ser un borrador no se pueden entregar unidades.',
  no_units: 'Indica al menos una unidad.',
  invalid_collector: 'Quien recoge tiene que ser socio ahora, o haberlo sido en la fecha de corte.',
  automatic_unit:
    'En un reparto para todos los socios cada persona tiene su propia unidad, que no se puede quitar.',
  invalid_identifiers:
    'Este pedido no lleva números, o están vacíos, repetidos o son más que su cantidad.',
  identifiers_missing:
    'Los pedidos de artículos con número necesitan apuntar todos sus números antes de recogerse.',
  has_units: 'Alguien ya ha pedido en este reparto.',
  has_settled_units: 'Hay pedidos ya pagados o recogidos: deshaz antes esas marcas.',
  already_registered: 'Esta persona ya tiene su propia unidad.',
  extras_not_allowed: 'Este reparto no tiene unidades extra.',
  too_many_extras: 'Esta persona ya tiene el máximo de unidades extra.',
  already_picked_up: 'Una de las unidades ya estaba recogida.',
  already_paid: 'Una de las unidades ya estaba marcada como pagada.',
  article_exhausted: 'No quedan unidades suficientes de este artículo.',
  cap_below_requested: 'El límite de un artículo no puede ser menor que lo que ya se ha pedido.',
  article_person_limit: 'Es más de lo que una persona puede tener de este artículo.',
  article_not_numbered: 'Los números de este artículo no están descritos.',
  identifier_taken: 'Otra unidad de este artículo ya tiene ese número.',
  number_in_use: 'Un número que alguien ya tiene dejaría de existir.',
  not_enough_numbers: 'No hay números libres suficientes.',
  identifier_not_assigned: 'Esos números no están asignados a este pedido.',
  identifier_not_paid: 'Esos números no están pagados.',
  identifier_not_delivered: 'Esos números no están entregados.',
  quantity_below_paid: 'La cantidad no puede ser menor que lo ya pagado.',
  quantity_below_numbered:
    'La cantidad no puede ser menor que los números ya asignados: quita antes algunos.',
  quantity_below_delivered: 'La cantidad no puede ser menor que lo ya entregado.',
  account_required: 'Indica la cuenta en la que se hizo el pago.',
  license_already_processed: 'Alguna de las licencias ya estaba tramitada. Recarga la página.',
  license_not_processable: 'El club no tramita alguna de estas licencias.',
  no_federation_account:
    'No hay ninguna cuenta marcada para pagar a la federación (se marca al editar una cuenta de gastos, en Contabilidad).',
  not_expense_for_federation:
    'La cuenta para pagar a la federación tiene que ser de tipo «gastos».',
  account_not_asset: 'La cuenta en la que se paga tiene que ser de tipo «activo».',
  account_not_income: 'La cuenta de un reparto tiene que ser de tipo «ingresos».',
  no_distribution_account:
    'Este reparto no tiene cuenta para sus pagos y ninguna está marcada como la de los repartos por defecto.',
  unknown_user: 'La persona no existe.',
};

// The Spanish text for an API error code, or undefined when there is none (the caller then keeps the
// API's own message).
function errorText(code, apiMessage) {
  const text = texts[code];
  return typeof text === 'function' ? text(apiMessage) : text;
}

export { errorText };
